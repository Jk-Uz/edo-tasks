package crypt

import (
	"context"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MasterKeyEnv is the environment variable that holds the master key. It never has a
// default in the configuration or the repository (D25, D49).
const MasterKeyEnv = "EDO_DATA_MASTER_KEY"

// Key purposes in the data_key table.
const (
	PurposeData  = "DATA"
	PurposeIndex = "INDEX"
)

var (
	// ErrNoMasterKey: the environment does not give a master key; the backend refuses to start (D26).
	ErrNoMasterKey = errors.New(MasterKeyEnv + " is not set")
	// ErrWrongMasterKey: the master key does not open the stored data keys.
	ErrWrongMasterKey = errors.New("master key does not open the data keys")
)

// ParseMasterKey reads 32 bytes given as base64 (standard or URL alphabet, padded or not)
// or as 64 hex digits.
func ParseMasterKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, ErrNoMasterKey
	}
	if len(s) == 64 {
		if k, err := hex.DecodeString(s); err == nil {
			return k, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if k, err := enc.DecodeString(s); err == nil && len(k) == 32 {
			return k, nil
		}
	}
	return nil, fmt.Errorf("%s must be 32 random bytes, base64-encoded (openssl rand -base64 32) or as 64 hex digits", MasterKeyEnv)
}

// Load opens the data keys with the master key, making the DATA and INDEX keys first when
// the installation has none yet (D27). A wrong master key is refused (D26).
func Load(ctx context.Context, pool *pgxpool.Pool, master []byte) (*Vault, error) {
	kek, err := gcm(master)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", MasterKeyEnv, err)
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// Two instances starting together must not both create keys.
	if _, err := tx.Exec(ctx, `lock table data_key in share row exclusive mode`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `select id, purpose, wrapped, retired_at is not null from data_key order by id`)
	if err != nil {
		return nil, err
	}
	type stored struct {
		id      int64
		purpose string
		wrapped []byte
		retired bool
	}
	keys, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (k stored, err error) {
		err = r.Scan(&k.id, &k.purpose, &k.wrapped, &k.retired)
		return
	})
	if err != nil {
		return nil, err
	}
	created := false
	for _, purpose := range []string{PurposeData, PurposeIndex} {
		has := false
		for _, k := range keys {
			has = has || (k.purpose == purpose && !k.retired)
		}
		if has {
			continue
		}
		raw := randomBytes(32)
		wrapped := wrap(kek, purpose, raw)
		var id int64
		if err := tx.QueryRow(ctx, `insert into data_key (purpose, wrapped) values ($1, $2) returning id`, purpose, wrapped).Scan(&id); err != nil {
			return nil, err
		}
		keys = append(keys, stored{id: id, purpose: purpose, wrapped: wrapped})
		created = true
	}

	data := map[int64][]byte{}
	var current int64
	var index []byte
	for _, k := range keys {
		raw, err := unwrap(kek, k.purpose, k.wrapped)
		if err != nil {
			return nil, ErrWrongMasterKey
		}
		switch k.purpose {
		case PurposeData:
			data[k.id] = raw
			if !k.retired {
				current = k.id // the newest active key seals new values (D29)
			}
		case PurposeIndex:
			if !k.retired {
				index = raw
			}
		}
	}
	v, err := newVault(current, data, index)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	slog.Info("crypt: data keys ready", "created", created, "dataKey", current)
	return v, nil
}

// wrap seals a data key under the master key; the purpose is bound as associated data.
func wrap(kek cipher.AEAD, purpose string, raw []byte) []byte {
	nonce := randomBytes(kek.NonceSize())
	return kek.Seal(nonce, nonce, raw, []byte(dataKeyWrapPurpose+purpose))
}

func unwrap(kek cipher.AEAD, purpose string, wrapped []byte) ([]byte, error) {
	n := kek.NonceSize()
	if len(wrapped) < n {
		return nil, ErrWrongMasterKey
	}
	return kek.Open(nil, wrapped[:n], wrapped[n:], []byte(dataKeyWrapPurpose+purpose))
}
