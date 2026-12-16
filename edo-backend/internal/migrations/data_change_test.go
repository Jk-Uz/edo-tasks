package migrations_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/db"
	"edo-backend/internal/migrations"
)

// changeLogPool migrates a fresh schema and returns a pool opened the way the server
// opens it (db.Open), so the actor reaches the database.
func changeLogPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	raw, schema := open(t)
	ctx := context.Background()
	r, err := migrations.New(ctx, raw, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Up(ctx); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw.Config().ConnString())
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

type change struct {
	Op, Source         string
	RowID, Request, IP *string
	Actor              *int64
	OldRow, NewRow     map[string]any
}

func changes(t *testing.T, pool *pgxpool.Pool, table string, afterID int64) []change {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`select op, source, row_id, request, ip, actor_id, old_row, new_row
		   from data_change where table_name = $1 and id > $2 order by id`, table, afterID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var list []change
	for rows.Next() {
		var c change
		if err := rows.Scan(&c.Op, &c.Source, &c.RowID, &c.Request, &c.IP, &c.Actor, &c.OldRow, &c.NewRow); err != nil {
			t.Fatal(err)
		}
		list = append(list, c)
	}
	return list
}

func lastChange(t *testing.T, pool *pgxpool.Pool) int64 {
	var id int64
	pool.QueryRow(context.Background(), `select coalesce(max(id), 0) from data_change`).Scan(&id)
	return id
}

// Every table is either logged or listed in data_change_skip with a reason.
func TestDataChangeCoversEveryTable(t *testing.T) {
	pool := changeLogPool(t)
	rows, err := pool.Query(context.Background(), `
		select c.relname from pg_class c
		 where c.relnamespace = current_schema()::regnamespace and c.relkind in ('r', 'p') and not c.relispartition
		   and not exists (select 1 from pg_trigger g where g.tgrelid = c.oid and g.tgname = 'edo_data_change_row')
		   and c.relname not in (select table_name from data_change_skip)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		rows.Scan(&name)
		t.Errorf("table %s is neither logged in data_change nor listed in data_change_skip", name)
	}
}

func TestDataChangeRecordsWhoAndWhat(t *testing.T) {
	pool := changeLogPool(t)
	ctx := context.Background()
	var emp int64
	if err := pool.QueryRow(ctx, `insert into employee (full_name, login, password_hash) values ('Test Admin', 'test.admin', 'secret-hash') returning id`).Scan(&emp); err != nil {
		t.Fatal(err)
	}
	start := lastChange(t, pool)

	site := db.WithActor(ctx, db.Actor{Source: db.SourceApp, EmployeeID: emp, IP: "10.0.0.7", Request: "POST /api/references"})
	var id int64
	if err := pool.QueryRow(site, `insert into reference_item (kind, code, name) values ('DOC_TYPE', 'x', '{"uz":"Xat"}') returning id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(site, `update reference_item set sort_order = 5 where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(site, `update reference_item set sort_order = 5 where id = $1`, id); err != nil { // no change: no line
		t.Fatal(err)
	}
	// a background job, then a direct session that tells nothing about itself
	if _, err := pool.Exec(ctx, `update reference_item set active = false where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	conn.Exec(ctx, `select set_config('edo.source', '', false), set_config('edo.actor_id', '', false)`)
	if _, err := conn.Exec(ctx, `delete from reference_item where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	conn.Conn().PgConn().CustomData()["edo.actor"] = nil // make the pool send the actor again
	conn.Release()

	got := changes(t, pool, "reference_item", start)
	if len(got) != 4 {
		t.Fatalf("want 4 lines (insert, update, update, delete), got %d: %+v", len(got), got)
	}
	ins, upd, job, del := got[0], got[1], got[2], got[3]
	if ins.Op != "INSERT" || ins.Source != "APP" || ins.Actor == nil || *ins.Actor != emp || *ins.IP != "10.0.0.7" ||
		*ins.Request != "POST /api/references" || ins.OldRow != nil || ins.NewRow["code"] != "x" {
		t.Errorf("insert line: %+v", ins)
	}
	if upd.Op != "UPDATE" || upd.OldRow["sort_order"] != float64(0) || upd.NewRow["sort_order"] != float64(5) {
		t.Errorf("update line: %+v", upd)
	}
	if job.Source != "SYSTEM" || job.Actor != nil {
		t.Errorf("job line: %+v", job)
	}
	if del.Op != "DELETE" || del.Source != "DB" || del.NewRow != nil || del.OldRow["code"] != "x" || *del.RowID != *ins.RowID {
		t.Errorf("delete line: %+v", del)
	}

	// The password hash is never in the log, but its change is visible.
	start = lastChange(t, pool)
	pool.Exec(ctx, `update employee set password_hash = 'other-hash' where id = $1`, emp)
	pw := changes(t, pool, "employee", start)
	if len(pw) != 1 {
		t.Fatalf("password change: want 1 line, got %d", len(pw))
	}
	o, n := pw[0].OldRow["password_hash"].(string), pw[0].NewRow["password_hash"].(string)
	if o == "secret-hash" || n == "other-hash" || o == n || o[:3] != "***" {
		t.Errorf("password hash not masked: %q -> %q", o, n)
	}
}

func TestDataChangeUndoAndAppendOnly(t *testing.T) {
	pool := changeLogPool(t)
	ctx := context.Background()
	var id int64
	pool.QueryRow(ctx, `insert into reference_item (kind, code, name, sort_order) values ('DOC_TYPE', 'u', '{"uz":"Buyruq"}', 3) returning id`).Scan(&id)

	// A spoilt row gets its old values back.
	start := lastChange(t, pool)
	pool.Exec(ctx, `update reference_item set name = '{"uz":"Buzilgan"}', sort_order = 9 where id = $1`, id)
	var changeID int64
	pool.QueryRow(ctx, `select id from data_change where id > $1 and table_name = 'reference_item' and op = 'UPDATE'`, start).Scan(&changeID)
	if _, err := pool.Exec(ctx, `select edo_data_change_undo($1)`, changeID); err != nil {
		t.Fatal(err)
	}
	var name string
	var order int
	pool.QueryRow(ctx, `select name ->> 'uz', sort_order from reference_item where id = $1`, id).Scan(&name, &order)
	if name != "Buyruq" || order != 3 {
		t.Errorf("after undo of update: %q %d", name, order)
	}
	// Undoing it again is refused: the row is no longer what that change left.
	if _, err := pool.Exec(ctx, `select edo_data_change_undo($1)`, changeID); err == nil {
		t.Error("undo of a change the row has moved past was allowed")
	}

	// A deleted row comes back with the same id.
	start = lastChange(t, pool)
	pool.Exec(ctx, `delete from reference_item where id = $1`, id)
	pool.QueryRow(ctx, `select id from data_change where id > $1 and table_name = 'reference_item' and op = 'DELETE'`, start).Scan(&changeID)
	if _, err := pool.Exec(ctx, `select edo_data_change_undo($1)`, changeID); err != nil {
		t.Fatal(err)
	}
	pool.QueryRow(ctx, `select name ->> 'uz' from reference_item where id = $1`, id).Scan(&name)
	if name != "Buyruq" {
		t.Errorf("deleted row not restored: %q", name)
	}

	// TRUNCATE keeps every row it removes.
	start = lastChange(t, pool)
	if _, err := pool.Exec(ctx, `truncate reference_item cascade`); err != nil {
		t.Fatal(err)
	}
	var kept int
	pool.QueryRow(ctx, `select count(*) from data_change where id > $1 and table_name = 'reference_item' and op = 'TRUNCATE' and old_row ->> 'code' = 'u'`, start).Scan(&kept)
	if kept != 1 {
		t.Errorf("truncate: %d lines keep the row, want 1", kept)
	}

	// Nobody changes or removes the log.
	for _, q := range []string{`update data_change set actor_id = 1`, `delete from data_change`, `truncate data_change`} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Errorf("%s was allowed", q)
		}
	}
}
