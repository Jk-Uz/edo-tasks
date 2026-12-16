package convert

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/crypt"
)

// The content kept in the logs is sealed once, with its meaning unchanged (D42). The logs
// are append-only: their trigger is switched off for this transaction only, and the
// conversion's audit_log line says what was done.

// historyKeys are the content keys of task_history values (task.historyContent).
var historyKeys = []string{"text", "basisDocNo", "custom"}

// logColumns: for each table copied into data_change, its sealed columns.
var logColumns = map[string]map[string]crypt.Field{
	"task":        {"text": crypt.TaskText, "basis_doc_no": crypt.TaskBasisDocNo, "custom": crypt.TaskCustom},
	"task_series": {"text": crypt.SeriesText, "custom": crypt.SeriesCustom},
	"task_draft":  {"payload": crypt.DraftPayload},
	"task_entry":  {"text": crypt.EntryText},
	"attachment":  {"file_name": crypt.AttachmentName},
}

func convertLogs(ctx context.Context, tx pgx.Tx, v *crypt.Vault, hasLog bool, c counts) error {
	triggers := [][2]string{{"task_history", "task_history_append_only"}, {"audit_log", "audit_log_append_only"}}
	if hasLog {
		triggers = append(triggers, [2]string{"data_change", "data_change_append_only"})
	}
	for _, t := range triggers {
		if _, err := tx.Exec(ctx, `alter table `+t[0]+` disable trigger `+t[1]); err != nil {
			return err
		}
	}

	// task_history: the comment, and the content keys of the values.
	if err := sealColumn(ctx, tx, v, "task_history", "comment", crypt.HistoryComment, c); err != nil {
		return err
	}
	if err := sealJSONKeys(ctx, tx, v, "task_history", []string{"old_value", "new_value"}, `true`, crypt.HistoryValue, historyKeys, c); err != nil {
		return err
	}
	// notification: comments and reasons in the payload.
	if err := sealJSONKeys(ctx, tx, v, "notification", []string{"payload"}, `true`, crypt.NotificationValue, []string{"comment", "reason"}, c); err != nil {
		return err
	}
	// audit_log: the file names of downloads and refused uploads.
	if err := sealJSONKeys(ctx, tx, v, "audit_log", []string{"details"}, `action in ('FILE_DOWNLOADED', 'FILE_REJECTED')`,
		crypt.AuditDetailsValue, []string{"name"}, c); err != nil {
		return err
	}
	if hasLog {
		if err := convertChangeLog(ctx, tx, v, c); err != nil {
			return err
		}
	}

	for _, t := range triggers {
		if _, err := tx.Exec(ctx, `alter table `+t[0]+` enable trigger `+t[1]); err != nil {
			return err
		}
	}
	return nil
}

// sealJSONKeys seals the given keys of the jsonb columns of a table, where they hold
// something that is not sealed yet.
func sealJSONKeys(ctx context.Context, tx pgx.Tx, v *crypt.Vault, table string, columns []string, where string,
	f crypt.Field, keys []string, c counts) error {
	for _, column := range columns {
		col := pgx.Identifier{column}.Sanitize()
		rows, err := tx.Query(ctx, `select id, `+col+` from `+table+` where `+where+` and jsonb_typeof(`+col+`) = 'object' and `+col+` ?| $1`, keys)
		if err != nil {
			return err
		}
		type row struct {
			id  int64
			raw []byte
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x row, err error) {
			err = r.Scan(&x.id, &x.raw)
			return
		})
		if err != nil {
			return err
		}
		for _, x := range list {
			out, changed, err := sealKeys(v, x.raw, true, func(k string) (crypt.Field, bool) {
				for _, want := range keys {
					if k == want {
						return f, true
					}
				}
				return "", false
			})
			if err != nil {
				return err
			}
			if !changed {
				continue
			}
			if _, err := tx.Exec(ctx, `update `+table+` set `+col+` = $2 where id = $1`, x.id, out); err != nil {
				return err
			}
			c[table+"."+column]++
		}
	}
	return nil
}

// sealKeys seals the values of a JSON object whose key fieldOf names, unless already
// sealed. With asJSON the value is sealed as its JSON, as Vault.SealFields does (history
// values, payloads, details). Without it the object is a copy of a row (data_change): a
// string is a column's text and is sealed as it is, an object (a jsonb column of old) as
// its JSON text, which is what the column holds now.
func sealKeys(v *crypt.Vault, raw []byte, asJSON bool, fieldOf func(string) (crypt.Field, bool)) ([]byte, bool, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw, false, nil
	}
	changed := false
	for k, x := range m {
		f, ok := fieldOf(k)
		if !ok || len(x) == 0 || string(x) == "null" {
			continue
		}
		var s string
		isString := json.Unmarshal(x, &s) == nil
		if isString && (s == "" || crypt.IsSealed(s)) {
			continue
		}
		if asJSON || !isString {
			s = string(x)
		}
		sealed, _ := json.Marshal(v.Seal(f, s))
		m[k] = sealed
		changed = true
	}
	if !changed {
		return raw, false, nil
	}
	out, err := json.Marshal(m)
	return out, true, err
}

// convertChangeLog seals the copies of content columns in data_change (D9): the lines
// written before the switch, and those this conversion has just written.
func convertChangeLog(ctx context.Context, tx pgx.Tx, v *crypt.Vault, c counts) error {
	rows, err := tx.Query(ctx, `select id, table_name, old_row, new_row from data_change where table_name = any($1)`,
		[]string{"task", "task_series", "task_draft", "task_entry", "attachment"})
	if err != nil {
		return err
	}
	type line struct {
		id       int64
		table    string
		old, new []byte
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x line, err error) {
		err = r.Scan(&x.id, &x.table, &x.old, &x.new)
		return
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		fieldOf := func(k string) (crypt.Field, bool) {
			f, ok := logColumns[x.table][k]
			return f, ok
		}
		old, oc, err := sealIfObject(v, x.old, fieldOf)
		if err != nil {
			return err
		}
		new, nc, err := sealIfObject(v, x.new, fieldOf)
		if err != nil {
			return err
		}
		if !oc && !nc {
			continue
		}
		if _, err := tx.Exec(ctx, `update data_change set old_row = $2, new_row = $3 where id = $1`, x.id, old, new); err != nil {
			return err
		}
		c["data_change"]++
	}
	// A plain file hash would let anyone confirm a known document (D21): the copies get the
	// row's keyed hash, or none when the row is gone.
	_, err = tx.Exec(ctx, `
		update data_change d
		   set old_row = case when d.old_row ? 'sha256'
		                      then jsonb_set(d.old_row, '{sha256}', to_jsonb(coalesce((select a.sha256 from attachment a where a.id::text = d.row_id), '\x'::bytea)))
		                      else d.old_row end,
		       new_row = case when d.new_row ? 'sha256'
		                      then jsonb_set(d.new_row, '{sha256}', to_jsonb(coalesce((select a.sha256 from attachment a where a.id::text = d.row_id), '\x'::bytea)))
		                      else d.new_row end
		 where d.table_name = 'attachment'`)
	return err
}

func sealIfObject(v *crypt.Vault, raw []byte, fieldOf func(string) (crypt.Field, bool)) ([]byte, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	return sealKeys(v, raw, false, fieldOf)
}

// vacuum rewrites the converted tables, so the old row versions with plaintext leave the
// disk (D39). A failure does not stop the start; it is logged for the operator.
func vacuum(ctx context.Context, pool *pgxpool.Pool) {
	tables := append([]string{}, contentTables...)
	var hasLog bool
	if pool.QueryRow(ctx, `select to_regclass('data_change') is not null`).Scan(&hasLog) == nil && hasLog {
		tables = append(tables, "data_change")
	}
	for _, t := range tables {
		if _, err := pool.Exec(ctx, `vacuum full `+t); err != nil {
			slog.Error("crypt: VACUUM FULL failed; run it by hand so the old plaintext row versions leave the disk", "table", t, "err", err)
		}
	}
}
