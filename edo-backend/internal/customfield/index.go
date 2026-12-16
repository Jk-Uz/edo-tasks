package customfield

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/crypt"
)

// A task's custom field values are sealed whole (task.custom). The values of filterable
// fields are also kept as keyed hashes in task.custom_index, so the list can filter by
// equality without opening every task (D20).

// Querier is a pool or a transaction.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// FilterableCodes returns the codes of the fields marked filterable, active or not.
func FilterableCodes(ctx context.Context, q Querier) (map[string]bool, error) {
	rows, err := q.Query(ctx, `select code from custom_field where filterable`)
	if err != nil {
		return nil, err
	}
	codes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	out := map[string]bool{}
	for _, c := range codes {
		out[c] = true
	}
	return out, err
}

// FilterText is a stored value as the filter compares it: text as it is, a number or a
// boolean in its JSON form ("5", "true"). A multi-select value gives one text per option.
func FilterText(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return []string{x}
	case bool:
		return []string{strconv.FormatBool(x)}
	case []string:
		return x
	case []any:
		var out []string
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return nil
		}
		return []string{string(b)}
	}
}

// Index returns the custom_index of a task with these values.
func Index(v *crypt.Vault, filterable map[string]bool, values map[string]any) []int64 {
	out := []int64{}
	for code, val := range values {
		if !filterable[code] {
			continue
		}
		for _, s := range FilterText(val) {
			out = append(out, v.Value(code, s))
		}
	}
	return out
}

// Open reads a sealed custom field object; "" or nil is no values.
func Open(v *crypt.Vault, f crypt.Field, sealed *string) (map[string]any, error) {
	out := map[string]any{}
	if sealed == nil {
		return out, nil
	}
	if err := v.OpenJSON(f, *sealed, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// Reindex recomputes task.custom_index of every task, after a field became filterable or
// stopped being so. With a few hundred tasks this takes well under a second, so it runs in
// the request (D56).
func Reindex(ctx context.Context, tx pgx.Tx, v *crypt.Vault) error {
	filterable, err := FilterableCodes(ctx, tx)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `select id, custom from task for update`)
	if err != nil {
		return err
	}
	type row struct {
		id     int64
		custom *string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x row, err error) {
		err = r.Scan(&x.id, &x.custom)
		return
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		values, err := Open(v, crypt.TaskCustom, x.custom)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update task set custom_index = $2 where id = $1 and custom_index is distinct from $2`,
			x.id, Index(v, filterable, values)); err != nil {
			return err
		}
	}
	return nil
}

// inUse reports whether any task or series has a value for the field.
func inUse(ctx context.Context, q Querier, v *crypt.Vault, code string) (bool, error) {
	for _, src := range []struct {
		sql   string
		field crypt.Field
	}{{`select custom from task where custom is not null`, crypt.TaskCustom},
		{`select custom from task_series where custom is not null`, crypt.SeriesCustom}} {
		rows, err := q.Query(ctx, src.sql)
		if err != nil {
			return false, err
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[*string])
		if err != nil {
			return false, err
		}
		for _, sealed := range list {
			values, err := Open(v, src.field, sealed)
			if err != nil {
				return false, err
			}
			if _, ok := values[code]; ok {
				return true, nil
			}
		}
	}
	return false, nil
}
