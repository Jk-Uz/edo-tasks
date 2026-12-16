// Package convert seals the task content that was stored before encryption, once, at the
// backend's first start with a master key (docs/data-encryption.md, section 11, D47).
//
// It runs after the schema migrations and before the server opens its port, and is safe
// to start again at any point: every step skips what is already done.
//
//  1. Files: each stored object without a file key is encrypted under a new storage key.
//     (This step runs at every start; normally it finds nothing.)
//  2. Rows, in one transaction that locks the content tables: every plain value is sealed,
//     the search and filter indexes are filled, the content in the append-only logs is
//     sealed too (D42), and CHECK constraints are added so the database refuses plaintext
//     from then on, also from an older container still running during the deploy.
//  3. VACUUM FULL, so the old row versions holding plaintext leave the disk (D39).
//  4. A marker in system_setting (crypt.converted_at): later starts skip steps 2 and 3.
package convert

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/crypt"
	"edo-backend/internal/customfield"
	"edo-backend/internal/db"
	"edo-backend/internal/file"
	"edo-backend/internal/history"
)

// Marker is the system_setting key written when the conversion has finished.
const Marker = "crypt.converted_at"

// sealedColumn is a column whose every value must be sealed; the CHECK constraint names
// follow it (<table>_<column>_sealed).
type sealedColumn struct {
	table, column string
	field         crypt.Field
}

// Sealed lists the columns that hold only sealed values after the conversion (D7). The
// column test in the server package checks the same list against real rows.
var Sealed = []sealedColumn{
	{"task", "text", crypt.TaskText},
	{"task", "basis_doc_no", crypt.TaskBasisDocNo},
	{"task", "custom", crypt.TaskCustom},
	{"task_series", "text", crypt.SeriesText},
	{"task_series", "custom", crypt.SeriesCustom},
	{"task_draft", "payload", crypt.DraftPayload},
	{"task_entry", "text", crypt.EntryText},
	{"task_history", "comment", crypt.HistoryComment},
	{"attachment", "file_name", crypt.AttachmentName},
	{"attachment", "file_key", crypt.AttachmentFileKey},
}

// SealedColumns is Sealed as table.column, for tests and checks.
func SealedColumns() map[string]crypt.Field {
	out := map[string]crypt.Field{}
	for _, c := range Sealed {
		out[c.table+"."+c.column] = c.field
	}
	return out
}

// counts is what the conversion did, for the log.
type counts map[string]int

func (c counts) any() bool {
	for _, n := range c {
		if n > 0 {
			return true
		}
	}
	return false
}

// Run converts what is still plain. store is the file storage.
func Run(ctx context.Context, pool *pgxpool.Pool, v *crypt.Vault, store file.Storage) error {
	ctx = db.WithActor(ctx, db.Actor{Source: db.SourceSystem, Request: "data encryption"})
	n, err := convertFiles(ctx, pool, v, store)
	if err != nil {
		return fmt.Errorf("crypt: converting files: %w", err)
	}

	var done bool
	if err := pool.QueryRow(ctx, `select exists (select 1 from system_setting where key = $1)`, Marker).Scan(&done); err != nil {
		return err
	}
	if !done {
		c := counts{"files": n}
		if err := db.InTx(ctx, pool, func(tx pgx.Tx) error { return convertRows(ctx, tx, v, c) }); err != nil {
			return fmt.Errorf("crypt: converting rows: %w", err)
		}
		if c.any() {
			vacuum(ctx, pool)
		}
		args := []any{}
		for k, n := range c {
			args = append(args, k, n)
		}
		slog.Info("crypt: conversion finished", args...)
	}

	var missing int
	if err := pool.QueryRow(ctx, `select count(*) from attachment where file_key is null`).Scan(&missing); err != nil {
		return err
	}
	if missing > 0 {
		slog.Error("crypt: attachments without file_key: "+fmt.Sprint(missing)+" (their stored objects are missing; they cannot be downloaded)", "count", missing)
	} else {
		slog.Info("crypt: attachments without file_key: 0")
	}
	return nil
}

// convertFiles encrypts every stored object that has no file key yet. Attachment rows that
// share an object (a draft's files copied to the task, a series' files) share its key.
func convertFiles(ctx context.Context, pool *pgxpool.Pool, v *crypt.Vault, store file.Storage) (int, error) {
	rows, err := pool.Query(ctx, `select storage_key, min(content_type) from attachment where file_key is null group by storage_key order by 1`)
	if err != nil {
		return 0, err
	}
	type object struct{ key, contentType string }
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (o object, err error) {
		err = r.Scan(&o.key, &o.contentType)
		return
	})
	if err != nil {
		return 0, err
	}
	done := 0
	for _, o := range list {
		body, err := store.Open(ctx, o.key)
		if errors.Is(err, file.ErrNotStored) {
			slog.Warn("crypt: a stored file is missing; its attachments stay without a file key", "storageKey", o.key)
			continue
		}
		if err != nil {
			return done, err
		}
		h := v.FileHash()
		newKey := file.NewKey()
		sealed, err := file.PutEncrypted(ctx, store, v, newKey, io.TeeReader(body, h), o.contentType)
		body.Close()
		if err != nil {
			return done, err
		}
		if _, err := pool.Exec(ctx,
			`update attachment set storage_key = $2, file_key = $3, sha256 = $4 where storage_key = $1 and file_key is null`,
			o.key, newKey, sealed, h.Sum(nil)); err != nil {
			store.Delete(ctx, newKey) // the old object is still in place; the next start tries again
			return done, err
		}
		if err := store.Delete(ctx, o.key); err != nil {
			slog.Warn("crypt: the plain copy of a converted file could not be deleted; delete it by hand", "storageKey", o.key, "err", err)
		}
		done++
	}
	return done, nil
}

// contentTables are locked for the conversion, so nothing writes plaintext meanwhile.
var contentTables = []string{"task", "task_series", "task_draft", "task_entry", "task_history", "attachment", "notification", "audit_log"}

func convertRows(ctx context.Context, tx pgx.Tx, v *crypt.Vault, c counts) error {
	var hasLog bool // data_change (migration 20)
	if err := tx.QueryRow(ctx, `select to_regclass('data_change') is not null`).Scan(&hasLog); err != nil {
		return err
	}
	tables := contentTables
	if hasLog {
		tables = append(tables, "data_change")
	}
	if _, err := tx.Exec(ctx, `lock table `+strings.Join(tables, ", ")+` in exclusive mode`); err != nil {
		return err
	}

	filterable, err := customfield.FilterableCodes(ctx, tx)
	if err != nil {
		return err
	}
	if err := convertTasks(ctx, tx, v, filterable, c); err != nil {
		return err
	}
	for _, col := range []struct {
		table, column string
		field         crypt.Field
	}{
		{"task_series", "text", crypt.SeriesText},
		{"task_series", "custom", crypt.SeriesCustom},
		{"task_draft", "payload", crypt.DraftPayload},
		{"task_entry", "text", crypt.EntryText},
		{"attachment", "file_name", crypt.AttachmentName},
	} {
		if err := sealColumn(ctx, tx, v, col.table, col.column, col.field, c); err != nil {
			return err
		}
	}
	if err := convertLogs(ctx, tx, v, hasLog, c); err != nil {
		return err
	}
	for _, col := range Sealed {
		name := col.table + "_" + col.column + "_sealed"
		if _, err := tx.Exec(ctx, fmt.Sprintf(`
			do $$ begin
			    if not exists (select 1 from pg_constraint where conname = %[1]s and conrelid = %[2]s::regclass) then
			        alter table %[3]s add constraint %[4]s check (%[5]s is null or %[5]s = '' or %[5]s like 'enc:v2:%%');
			    end if;
			end $$`,
			quote(name), quote(col.table), pgx.Identifier{col.table}.Sanitize(), pgx.Identifier{name}.Sanitize(),
			pgx.Identifier{col.column}.Sanitize())); err != nil {
			return fmt.Errorf("check on %s.%s: %w", col.table, col.column, err)
		}
	}
	if _, err := tx.Exec(ctx,
		`insert into system_setting (key, value) values ($1, to_jsonb(now()::text)) on conflict (key) do nothing`, Marker); err != nil {
		return err
	}
	if c.any() {
		details, _ := json.Marshal(map[string]any{"op": "data encryption conversion", "counts": c,
			"why": "task content is stored encrypted from now on; the content kept in the append-only logs was sealed once, with the same meaning (docs/data-encryption.md, D42)"})
		if _, err := tx.Exec(ctx, `insert into audit_log (action, object_type, details) values ($1, 'database', $2)`,
			history.ActionDataEncrypted, details); err != nil {
			return err
		}
	}
	return nil
}

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// open returns the plain form of a stored value, which may already be sealed.
func open(v *crypt.Vault, f crypt.Field, s string) (string, error) {
	if crypt.IsSealed(s) {
		return v.Open(f, s)
	}
	return s, nil
}

// convertTasks seals a task's text, basis document number and custom values, and fills
// its search and filter indexes.
func convertTasks(ctx context.Context, tx pgx.Tx, v *crypt.Vault, filterable map[string]bool, c counts) error {
	rows, err := tx.Query(ctx, `select id, coalesce(text, ''), coalesce(basis_doc_no, ''), coalesce(custom, '') from task order by id`)
	if err != nil {
		return err
	}
	type row struct {
		id                  int64
		text, basis, custom string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x row, err error) {
		err = r.Scan(&x.id, &x.text, &x.basis, &x.custom)
		return
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		if crypt.IsSealed(x.text) && crypt.IsSealed(x.custom) && (x.basis == "" || crypt.IsSealed(x.basis)) {
			continue
		}
		text, err := open(v, crypt.TaskText, x.text)
		if err != nil {
			return err
		}
		basis, err := open(v, crypt.TaskBasisDocNo, x.basis)
		if err != nil {
			return err
		}
		customJSON, err := open(v, crypt.TaskCustom, x.custom)
		if err != nil {
			return err
		}
		values := map[string]any{}
		if customJSON != "" {
			if err := json.Unmarshal([]byte(customJSON), &values); err != nil {
				return fmt.Errorf("task %d: custom values: %w", x.id, err)
			}
		}
		sealedCustom, err := v.SealJSON(crypt.TaskCustom, values)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`update task set text = nullif($2, ''), basis_doc_no = nullif($3, ''), custom = $4, search_words = $5, custom_index = $6 where id = $1`,
			x.id, v.Seal(crypt.TaskText, text), v.Seal(crypt.TaskBasisDocNo, basis), sealedCustom,
			v.Words(text, basis), customfield.Index(v, filterable, values)); err != nil {
			return err
		}
		c["tasks"]++
	}
	return nil
}

// sealColumn seals every plain value of one text column.
func sealColumn(ctx context.Context, tx pgx.Tx, v *crypt.Vault, table, column string, f crypt.Field, c counts) error {
	col := pgx.Identifier{column}.Sanitize()
	tbl := pgx.Identifier{table}.Sanitize()
	rows, err := tx.Query(ctx, `select id, `+col+` from `+tbl+` where `+col+` <> '' and `+col+` not like 'enc:v2:%'`)
	if err != nil {
		return err
	}
	type row struct {
		id    int64
		plain string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x row, err error) {
		err = r.Scan(&x.id, &x.plain)
		return
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		if _, err := tx.Exec(ctx, `update `+tbl+` set `+col+` = $2 where id = $1`, x.id, v.Seal(f, x.plain)); err != nil {
			return err
		}
	}
	c[table+"."+column] += len(list)
	return nil
}
