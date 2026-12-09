package migrations_test

// Schema tests against a real PostgreSQL (see EDO_TEST_DATABASE_URL in internal/server).

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/migrations"
)

func open(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	base := os.Getenv("EDO_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("EDO_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	rand.Read(b)
	schema := "t_" + hex.EncodeToString(b)

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "create schema "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(ctx, "drop schema "+schema+" cascade")
		admin.Close(ctx)
	})
	u, _ := url.Parse(base)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, schema
}

func TestUpDownUp(t *testing.T) {
	pool, schema := open(t)
	ctx := context.Background()
	r, err := migrations.New(ctx, pool, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	if err := r.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.Pending(ctx); n != 0 {
		t.Fatalf("%d pending after Up", n)
	}
	statuses, _ := r.Status(ctx)
	for range statuses { // every Down section must work, newest first
		if err := r.Down(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var left int
	pool.QueryRow(ctx,
		`select count(*) from information_schema.tables where table_schema = $1 and table_name <> 'goose_db_version'`,
		schema).Scan(&left)
	if left != 0 {
		t.Fatalf("%d tables left after rolling everything back", left)
	}
	if err := r.Up(ctx); err != nil { // and the schema can be built again
		t.Fatal(err)
	}
}

// seed creates the minimum rows a task needs and returns their ids.
type ids struct{ doc, typ, form, giver, e1, e2 int64 }

func seed(t *testing.T, pool *pgxpool.Pool) ids {
	t.Helper()
	ctx := context.Background()
	var x ids
	ref := func(kind, code string) (id int64) {
		if err := pool.QueryRow(ctx,
			`insert into reference_item (kind, code, name) values ($1, $2, jsonb_build_object('uz', $2::text)) returning id`,
			kind, code).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return
	}
	emp := func(login string) (id int64) {
		if err := pool.QueryRow(ctx,
			`insert into employee (full_name, login) values ($1, $1) returning id`, login).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return
	}
	x.doc, x.typ, x.form = ref("DOC_TYPE", "RT"), ref("TASK_TYPE", "IT"), ref("TASK_FORM", "AX")
	x.giver, x.e1, x.e2 = emp("giver"), emp("e1"), emp("e2")
	return x
}

func mustFail(t *testing.T, pool *pgxpool.Pool, what, wantInError, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	if err == nil {
		t.Errorf("%s: statement succeeded, want it rejected", what)
		return
	}
	if !strings.Contains(err.Error(), wantInError) {
		t.Errorf("%s: rejected for another reason: %v", what, err)
	}
}

func TestTaskStatusIsDerived(t *testing.T) {
	pool, schema := open(t)
	ctx := context.Background()
	r, _ := migrations.New(ctx, pool, schema)
	defer r.Close()
	if err := r.Up(ctx); err != nil {
		t.Fatal(err)
	}
	x := seed(t, pool)

	insert := func(number, recurrence, due string) {
		_, err := pool.Exec(ctx,
			`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
			 values ($1, $2, $3, $4, 'x', $5, 'EQUAL', $6, case when $7 = '' then null else edo_today() + $7::int end)`,
			number, x.doc, x.typ, x.form, x.giver, recurrence, due)
		if err != nil {
			t.Fatalf("insert %s: %v", number, err)
		}
	}
	insert("T-PAST", "ONCE", "-1")
	insert("T-TODAY", "ONCE", "0")
	insert("T-1", "ONCE", "1")
	insert("T-3", "ONCE", "3")
	insert("T-4", "ONCE", "4")
	insert("T-PERM", "PERMANENT", "")
	insert("T-DONE-LATE", "ONCE", "-5")
	pool.Exec(ctx, `update task set completed_at = now(), completed_late = true where number = 'T-DONE-LATE'`)

	want := map[string][2]string{ // number → status, deadline group
		"T-PAST":      {"OVERDUE", "OVERDUE"},
		"T-TODAY":     {"IN_PROGRESS", "TODAY"},
		"T-1":         {"IN_PROGRESS", "NEAR"},
		"T-3":         {"IN_PROGRESS", "NEAR"},
		"T-4":         {"IN_PROGRESS", ""},
		"T-PERM":      {"IN_PROGRESS", ""},
		"T-DONE-LATE": {"DONE", ""},
	}
	rows, err := pool.Query(ctx, `select number, status, coalesce(deadline_group, '') from task_v`)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for rows.Next() {
		var number, status, group string
		rows.Scan(&number, &status, &group)
		seen++
		if w := want[number]; w[0] != status || w[1] != group {
			t.Errorf("%s: status %s group %q, want %s %q", number, status, group, w[0], w[1])
		}
	}
	if seen != len(want) {
		t.Errorf("view returned %d rows, want %d", seen, len(want))
	}

	// The installation time zone decides what "today" is.
	var def, moved string
	pool.QueryRow(ctx, `select edo_today()::text`).Scan(&def)
	pool.Exec(ctx, `update system_setting set value = '"Pacific/Kiritimati"' where key = 'app.timezone'`) // UTC+14
	pool.QueryRow(ctx, `select (now() at time zone 'Pacific/Kiritimati')::date::text`).Scan(&moved)
	var got string
	pool.QueryRow(ctx, `select edo_today()::text`).Scan(&got)
	if got != moved {
		t.Errorf("edo_today() = %s after changing app.timezone, want %s (was %s)", got, moved, def)
	}
}

func TestSchemaRules(t *testing.T) {
	pool, schema := open(t)
	ctx := context.Background()
	r, _ := migrations.New(ctx, pool, schema)
	defer r.Close()
	if err := r.Up(ctx); err != nil {
		t.Fatal(err)
	}
	x := seed(t, pool)

	const insTask = `insert into task (number, doc_type_id, task_type_id, form_id, giver_id, distribution, recurrence, due_date)
	                 values ($1, $2, $3, $4, $5, 'MAIN_WITH_CO', $6, $7::date)`
	var taskID int64
	if err := pool.QueryRow(ctx, insTask+` returning id`, "RT-1", x.doc, x.typ, x.form, x.giver, "ONCE", "2030-01-01").Scan(&taskID); err != nil {
		t.Fatal(err)
	}

	// Numbers may repeat: tasks are numbered after their source document (00017).
	if _, err := pool.Exec(ctx, insTask, "RT-1", x.doc, x.typ, x.form, x.giver, "ONCE", "2030-01-01"); err != nil {
		t.Fatalf("a repeated number was refused: %v", err)
	}
	mustFail(t, pool, "one-off task without deadline", "task_check", insTask, "RT-2", x.doc, x.typ, x.form, x.giver, "ONCE", nil)
	mustFail(t, pool, "permanent task with deadline", "task_check", insTask, "RT-3", x.doc, x.typ, x.form, x.giver, "PERMANENT", "2030-01-01")

	const insEx = `insert into task_executor (task_id, employee_id, role, status) values ($1, $2, $3, $4)`
	if _, err := pool.Exec(ctx, insEx, taskID, x.e1, "MAIN", "IN_PROGRESS"); err != nil {
		t.Fatal(err)
	}
	mustFail(t, pool, "second main executor", "task_executor_one_main", insEx, taskID, x.e2, "MAIN", "IN_PROGRESS")
	mustFail(t, pool, "same person twice", "task_executor_one_active", insEx, taskID, x.e1, "CO", nil)
	mustFail(t, pool, "co-executor with a status", "task_executor_check", insEx, taskID, x.e2, "CO", "IN_PROGRESS")
	mustFail(t, pool, "main executor without a status", "task_executor_check", insEx, taskID, x.e2, "EQUAL", nil)
	if _, err := pool.Exec(ctx, insEx, taskID, x.e2, "CO", nil); err != nil {
		t.Errorf("co-executor without status rejected: %v", err)
	}
	// After the main executor is replaced, a new one can be assigned.
	pool.Exec(ctx, `update task_executor set status = 'REMOVED', removed_at = now() where task_id = $1 and role = 'MAIN'`, taskID)
	pool.Exec(ctx, `update task_executor set removed_at = now() where task_id = $1 and role = 'CO'`, taskID)
	if _, err := pool.Exec(ctx, insEx, taskID, x.e2, "MAIN", "IN_PROGRESS"); err != nil {
		t.Errorf("new main executor after replacement rejected: %v", err)
	}

	// History and audit cannot be rewritten.
	pool.Exec(ctx, `insert into task_history (task_id, action) values ($1, 'SENT')`, taskID)
	pool.Exec(ctx, `insert into audit_log (action) values ('LOGIN')`)
	mustFail(t, pool, "update task_history", "append-only", `update task_history set action = 'x'`)
	mustFail(t, pool, "delete task_history", "append-only", `delete from task_history`)
	mustFail(t, pool, "update audit_log", "append-only", `update audit_log set action = 'x'`)
	mustFail(t, pool, "delete audit_log", "append-only", `delete from audit_log`)

	// People and organisations.
	mustFail(t, pool, "login differing only by case", "employee_login_uq", `insert into employee (full_name, login) values ('x', 'GIVER')`)
	mustFail(t, pool, "malformed PINFL", "employee_pinfl_check", `insert into employee (full_name, login, pinfl) values ('x', 'p1', '123')`)
	mustFail(t, pool, "unsupported language", "employee_locale_check", `insert into employee (full_name, login, locale) values ('x', 'p2', 'en')`)
	mustFail(t, pool, "name without Uzbek text", "reference_item_name_check",
		`insert into reference_item (kind, code, name) values ('TASK_FORM', 'Z', '{"ru": "только русский"}')`)

	var orgType int64
	pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('ORG_TYPE', 'GOV', '{"uz": "Davlat organi"}') returning id`).Scan(&orgType)
	if _, err := pool.Exec(ctx, `insert into organization (code, name, type_id) values ('ROOT', '{"uz": "Qo''mita"}', $1)`, orgType); err != nil {
		t.Fatal(err)
	}
	mustFail(t, pool, "second root organisation", "organization_single_root",
		`insert into organization (code, name, type_id) values ('ROOT2', '{"uz": "x"}', $1)`, orgType)

	// One uploaded file belongs to at most one thing.
	var entryID int64
	pool.QueryRow(ctx, `insert into task_entry (task_id, author_id, kind, text) values ($1, $2, 'RESULT', 'x') returning id`, taskID, x.e1).Scan(&entryID)
	mustFail(t, pool, "file with two owners", "attachment_one_owner",
		`insert into attachment (task_id, entry_id, file_name, content_type, size, sha256, storage_key, uploaded_by)
		 values ($1, $2, 'a.pdf', 'application/pdf', 1, '\x00', 'k1', $3)`, taskID, entryID, x.e1)
}
