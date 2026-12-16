// Package crypt keeps EDO's task content unreadable to anyone who reaches the database or
// the file storage without going through the backend (docs/data-encryption.md).
//
// A master key from the environment (EDO_DATA_MASTER_KEY) wraps the data keys stored in
// the data_key table. The DATA key seals column values and file keys with AES-256-GCM;
// the INDEX key makes the keyed hashes (HMAC-SHA256) that let the database find rows by a
// word or a value without knowing what they say.
//
// A sealed value is text: enc:v2:<key id>:<base64url(nonce ‖ ciphertext ‖ tag)>. The
// associated data is the column ("task.text"), so a value can't be moved to another column
// unnoticed. NULL and "" are not sealed.
package crypt

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"strconv"
	"strings"
)

// Prefix starts every value sealed by a Vault.
const Prefix = "enc:v2:"

// ErrInvalid: the value is not sealed, was sealed for another column or with an unknown
// key, or was altered.
var ErrInvalid = errors.New("crypt: invalid or tampered value")

// Field names a column; it is the associated data of the values sealed for it.
type Field string

// The columns whose values are sealed (docs/data-encryption.md, D7). A new content column
// gets its constant here and a line in the column test.
const (
	TaskText           Field = "task.text"
	TaskBasisDocNo     Field = "task.basis_doc_no"
	TaskCustom         Field = "task.custom"
	SeriesText         Field = "task_series.text"
	SeriesCustom       Field = "task_series.custom"
	DraftPayload       Field = "task_draft.payload"
	EntryText          Field = "task_entry.text"
	HistoryComment     Field = "task_history.comment"
	HistoryValue       Field = "task_history.value" // content fields inside old_value / new_value
	AttachmentName     Field = "attachment.file_name"
	AttachmentFileKey  Field = "attachment.file_key"
	NotificationValue  Field = "notification.payload" // content fields inside the payload
	AuditDetailsValue  Field = "audit_log.details"    // content fields inside the details
	dataKeyWrapPurpose       = "data_key."
)

// Vault seals and opens values with the installation's data keys. It is safe for
// concurrent use.
type Vault struct {
	current int64                 // DATA key used for new values
	data    map[int64]cipher.AEAD // every DATA key that may still be read
	index   []byte                // INDEX key: HMAC key for search tokens and file hashes
}

// newVault builds a Vault from opened keys; tests and Load use it.
func newVault(current int64, dataKeys map[int64][]byte, indexKey []byte) (*Vault, error) {
	v := &Vault{current: current, data: map[int64]cipher.AEAD{}, index: indexKey}
	for id, k := range dataKeys {
		aead, err := gcm(k)
		if err != nil {
			return nil, err
		}
		v.data[id] = aead
	}
	if _, ok := v.data[current]; !ok {
		return nil, errors.New("crypt: the current data key is missing")
	}
	if len(indexKey) != 32 {
		return nil, errors.New("crypt: the index key must be 32 bytes")
	}
	return v, nil
}

// NewTestVault returns a Vault with fresh random keys, for tests that need no database.
func NewTestVault() *Vault {
	v, err := newVault(1, map[int64][]byte{1: randomBytes(32)}, randomBytes(32))
	if err != nil {
		panic(err)
	}
	return v
}

func gcm(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, errors.New("crypt: a key must be 32 bytes")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails (crypto/rand)
	return b
}

// IsSealed reports whether s looks like a value produced by Seal.
func IsSealed(s string) bool { return strings.HasPrefix(s, Prefix) }

// Seal encrypts plain for the column f. "" stays "".
func (v *Vault) Seal(f Field, plain string) string {
	if plain == "" {
		return ""
	}
	aead := v.data[v.current]
	nonce := randomBytes(aead.NonceSize())
	out := aead.Seal(nonce, nonce, []byte(plain), []byte(f))
	return Prefix + strconv.FormatInt(v.current, 10) + ":" + base64.RawURLEncoding.EncodeToString(out)
}

// SealPtr is Seal for a nullable column: nil stays nil, "" becomes nil.
func (v *Vault) SealPtr(f Field, plain *string) *string {
	if plain == nil || *plain == "" {
		return nil
	}
	s := v.Seal(f, *plain)
	return &s
}

// Open decrypts a value sealed for the column f. "" stays "". A plain value is an error:
// after the conversion every stored value is sealed (D13).
func (v *Vault) Open(f Field, sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if !IsSealed(sealed) {
		return "", fmt.Errorf("%w (%s holds a value that is not sealed)", ErrInvalid, f)
	}
	rest := sealed[len(Prefix):]
	i := strings.IndexByte(rest, ':')
	if i < 1 {
		return "", ErrInvalid
	}
	id, err := strconv.ParseInt(rest[:i], 10, 64)
	if err != nil {
		return "", ErrInvalid
	}
	aead, ok := v.data[id]
	if !ok {
		return "", fmt.Errorf("%w (data key %d is unknown)", ErrInvalid, id)
	}
	raw, err := base64.RawURLEncoding.DecodeString(rest[i+1:])
	if err != nil || len(raw) < aead.NonceSize()+aead.Overhead() {
		return "", ErrInvalid
	}
	n := aead.NonceSize()
	plain, err := aead.Open(nil, raw[:n], raw[n:], []byte(f))
	if err != nil {
		return "", fmt.Errorf("%w (%s)", ErrInvalid, f)
	}
	return string(plain), nil
}

// OpenPtr is Open for a nullable column.
func (v *Vault) OpenPtr(f Field, sealed *string) (*string, error) {
	if sealed == nil {
		return nil, nil
	}
	s, err := v.Open(f, *sealed)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// SealJSON seals the JSON form of x. A nil x gives "".
func (v *Vault) SealJSON(f Field, x any) (string, error) {
	if x == nil {
		return "", nil
	}
	b, err := json.Marshal(x)
	if err != nil {
		return "", err
	}
	return v.Seal(f, string(b)), nil
}

// OpenJSON opens a value sealed by SealJSON into x. "" leaves x as it is.
func (v *Vault) OpenJSON(f Field, sealed string, x any) error {
	s, err := v.Open(f, sealed)
	if err != nil || s == "" {
		return err
	}
	return json.Unmarshal([]byte(s), x)
}

// SealFields seals the named keys of m in place, each as the JSON of its value; absent
// and null keys are left alone. It keeps the shape of a jsonb value that SQL reads by
// other keys (history values, notification payloads, audit details), D8.
func (v *Vault) SealFields(f Field, m map[string]any, keys ...string) {
	for _, k := range keys {
		x, ok := m[k]
		if !ok || x == nil {
			continue
		}
		if s, err := v.SealJSON(f, x); err == nil {
			m[k] = s
		}
	}
}

// OpenFields opens every top-level string of a JSON object that is sealed, and returns
// the object again. Anything that is not an object comes back unchanged.
func (v *Vault) OpenFields(f Field, raw []byte) ([]byte, error) {
	if len(raw) == 0 || raw[0] != '{' || !strings.Contains(string(raw), Prefix) {
		return raw, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw, nil
	}
	for k, x := range m {
		var s string
		if json.Unmarshal(x, &s) != nil || !IsSealed(s) {
			continue
		}
		plain, err := v.Open(f, s)
		if err != nil {
			return nil, err
		}
		m[k] = json.RawMessage(plain)
	}
	return json.Marshal(m)
}

// mac returns a keyed hash under the INDEX key; domain keeps the uses apart.
func (v *Vault) mac(domain string) hash.Hash {
	h := hmac.New(sha256.New, v.index)
	h.Write([]byte(domain))
	return h
}

func token(h hash.Hash) int64 {
	return int64(binary.BigEndian.Uint64(h.Sum(nil)[:8]))
}

// FileHash returns a keyed hash for a file's bytes; write the bytes to it. It replaces
// the plain sha-256, which would let anyone with the database confirm that a known
// document is attached (D21).
func (v *Vault) FileHash() hash.Hash { return v.mac("file\x00") }

// Value is the token of one custom field value, for task.custom_index (D20).
func (v *Vault) Value(code, value string) int64 {
	h := v.mac("value\x00")
	h.Write([]byte(code))
	h.Write([]byte{0})
	h.Write([]byte(value))
	return token(h)
}

// wordToken is the token of one normalised word beginning.
func (v *Vault) wordToken(piece string) int64 {
	h := v.mac("word\x00")
	h.Write([]byte(piece))
	return token(h)
}
