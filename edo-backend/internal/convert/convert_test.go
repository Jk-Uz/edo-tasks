package convert_test

// The conversion against a real PostgreSQL (see EDO_TEST_DATABASE_URL in internal/server):
// a schema filled the way the release before encryption filled it, converted as the first
// start of the new release does.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/config"
	"edo-backend/internal/convert"
	"edo-backend/internal/crypt"
	"edo-backend/internal/db"
	"edo-backend/internal/file"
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
	pool, err := db.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, schema
}

// plain are the texts written before the switch; none may be readable afterwards.
var plain = []string{"shahridagi", "Xat-77", "maxfiy izoh", "Haftalik", "seriya izohi", "qoralama", "natija matni",
	"shartnoma.pdf", "eski matn", "yangi matn", "sabab matni", "qaytarish izohi", "hujjat mazmuni"}

func TestConversion(t *testing.T) {
	pool, schema := open(t)
	ctx := context.Background()
	r, err := migrations.New(ctx, pool, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.UpTo(ctx, 21); err != nil { // the schema before encryption
		t.Fatal(err)
	}
	q := func(sql string, args ...any) (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql+` returning id`, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return
	}
	ref := func(kind, code string) int64 {
		return q(`insert into reference_item (kind, code, name) values ($1, $2, jsonb_build_object('uz', $2::text))`, kind, code)
	}
	doc, typ, form := ref("DOC_TYPE", "RT"), ref("TASK_TYPE", "IT"), ref("TASK_FORM", "AX")
	giver := q(`insert into employee (full_name, login) values ('Giver', 'giver')`)
	e1 := q(`insert into employee (full_name, login) values ('E1', 'e1')`)
	q(`insert into custom_field (code, label, type, filterable) values ('hudud', '{"uz": "Hudud"}', 'TEXT', true)`)
	q(`insert into custom_field (code, label, type) values ('izoh', '{"uz": "Izoh"}', 'TEXT')`)

	task := q(`insert into task (number, doc_type_id, task_type_id, form_id, text, basis_doc_no, custom, giver_id, distribution, recurrence, due_date)
		values ('T-1', $1, $2, $3, 'Toshkent shahridagi shartnoma [[img:1]]', 'Xat-77', '{"hudud": "tsh", "izoh": "maxfiy izoh"}', $4, 'EQUAL', 'ONCE', '2030-01-01')`,
		doc, typ, form, giver)
	series := q(`insert into task_series (giver_id, doc_type_id, task_type_id, form_id, text, custom, distribution, recurrence, weekday, start_date)
		values ($1, $2, $3, $4, 'Haftalik hisobot', '{"izoh": "seriya izohi"}', 'EQUAL', 'WEEKLY', 1, current_date)`, giver, doc, typ, form)
	q(`insert into task_draft (author_id, payload) values ($1, '{"text": "qoralama matni"}')`, giver)
	q(`insert into task_entry (task_id, author_id, kind, text) values ($1, $2, 'RESULT', 'natija matni')`, task, e1)
	q(`insert into task_history (task_id, action, old_value, new_value, comment)
		values ($1, 'TASK_EDITED', '{"text": "eski matn", "dueDate": "2026-01-01"}', '{"text": "yangi matn"}', 'sabab matni')`, task)
	q(`insert into task_history (task_id, action, new_value) values ($1, 'OVERDUE', '{"status": "OVERDUE", "dueDate": "2026-01-01"}')`, task)
	q(`insert into notification (recipient_id, type, task_id, payload) values ($1, 'NTF-04', $2, '{"number": "T-1", "comment": "qaytarish izohi"}')`, e1, task)
	q(`insert into audit_log (action, object_type, details) values ('FILE_DOWNLOADED', 'file', '{"name": "shartnoma.pdf"}')`)
	q(`insert into audit_log (action, object_type, details) values ('ORG_CHANGED', 'employee', '{"op": "created"}')`)

	// Files: one object shared by a task's file and its series copy, and one whose object is gone.
	store, err := file.NewStorage(ctx, config.Files{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	content := []byte("%PDF hujjat mazmuni")
	if err := store.Put(ctx, "old/1", bytes.NewReader(content), int64(len(content)), "application/pdf"); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	att := q(`insert into attachment (task_id, file_name, content_type, size, sha256, storage_key, scan_status, uploaded_by)
		values ($1, 'shartnoma.pdf', 'application/pdf', $2, $3, 'old/1', 'SKIPPED', $4)`, task, len(content), sum[:], giver)
	q(`insert into attachment (series_id, file_name, content_type, size, sha256, storage_key, scan_status, uploaded_by)
		values ($1, 'shartnoma.pdf', 'application/pdf', $2, $3, 'old/1', 'SKIPPED', $4)`, series, len(content), sum[:], giver)
	gone := q(`insert into attachment (task_id, file_name, content_type, size, sha256, storage_key, scan_status, uploaded_by)
		values ($1, 'yoq.pdf', 'application/pdf', 1, '\x00', 'old/missing', 'SKIPPED', $2)`, task, giver)

	// The new release starts: migrations, keys, conversion.
	if err := r.Up(ctx); err != nil {
		t.Fatal(err)
	}
	v, err := crypt.Load(ctx, pool, []byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	if err := convert.Run(ctx, pool, v, store); err != nil {
		t.Fatal(err)
	}

	// Nothing readable is left in any table.
	dump := func() map[string]string {
		rows, err := pool.Query(ctx, `select tablename from pg_tables where schemaname = current_schema() order by 1`)
		if err != nil {
			t.Fatal(err)
		}
		tables, _ := pgx.CollectRows(rows, pgx.RowTo[string])
		out := map[string]string{}
		for _, tb := range tables {
			var s string
			pool.QueryRow(ctx, `select coalesce(string_agg(to_jsonb(x)::text, ' ' order by to_jsonb(x)::text), '') from `+
				pgx.Identifier{tb}.Sanitize()+` x`).Scan(&s)
			out[tb] = s
		}
		return out
	}
	before := dump()
	for tb, s := range before {
		for _, p := range plain {
			if strings.Contains(s, p) {
				t.Errorf("%s still holds %q", tb, p)
			}
		}
	}

	// Every value opens to what it was.
	var text, basis, custom string
	var words, index []int64
	pool.QueryRow(ctx, `select text, basis_doc_no, custom, search_words, custom_index from task where id = $1`, task).
		Scan(&text, &basis, &custom, &words, &index)
	if got, _ := v.Open(crypt.TaskText, text); got != "Toshkent shahridagi shartnoma [[img:1]]" {
		t.Errorf("text: %q", got)
	}
	if got, _ := v.Open(crypt.TaskBasisDocNo, basis); got != "Xat-77" {
		t.Errorf("basis: %q", got)
	}
	var values map[string]any
	if err := v.OpenJSON(crypt.TaskCustom, custom, &values); err != nil || values["hudud"] != "tsh" || values["izoh"] != "maxfiy izoh" {
		t.Errorf("custom: %v %v", values, err)
	}
	for _, w := range []string{"toshkent", "shahr", "xat 77", "ТОШКЕНТ"} {
		for _, tok := range v.Query(w) {
			if !slices.Contains(words, tok) {
				t.Errorf("search word %q not indexed", w)
			}
		}
	}
	if !slices.Contains(index, v.Value("hudud", "tsh")) || slices.Contains(index, v.Value("izoh", "maxfiy izoh")) {
		t.Errorf("custom index: %v", index)
	}
	opens := func(f crypt.Field, sql string, want string) {
		t.Helper()
		var s string
		if err := pool.QueryRow(ctx, sql).Scan(&s); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		if got, err := v.Open(f, s); err != nil || got != want {
			t.Errorf("%s: %q %v", sql, got, err)
		}
	}
	opens(crypt.SeriesText, `select text from task_series`, "Haftalik hisobot")
	opens(crypt.SeriesCustom, `select custom from task_series`, `{"izoh": "seriya izohi"}`)
	opens(crypt.DraftPayload, `select payload from task_draft`, `{"text": "qoralama matni"}`)
	opens(crypt.EntryText, `select text from task_entry`, "natija matni")
	opens(crypt.HistoryComment, `select comment from task_history where comment is not null`, "sabab matni")
	opens(crypt.AttachmentName, `select file_name from attachment where id = `+itoa(att), "shartnoma.pdf")
	jsonOpens := func(f crypt.Field, sql string, want ...string) {
		t.Helper()
		var raw []byte
		pool.QueryRow(ctx, sql).Scan(&raw)
		out, err := v.OpenFields(f, raw)
		var compact bytes.Buffer
		json.Compact(&compact, out)
		for _, w := range want {
			if err != nil || !strings.Contains(compact.String(), w) {
				t.Errorf("%s: %s %v, want %s", sql, out, err, w)
			}
		}
	}
	jsonOpens(crypt.HistoryValue, `select old_value from task_history where action = 'TASK_EDITED'`, `"text":"eski matn"`, `"dueDate":"2026-01-01"`)
	jsonOpens(crypt.HistoryValue, `select new_value from task_history where action = 'OVERDUE'`, `"dueDate":"2026-01-01"`)
	jsonOpens(crypt.NotificationValue, `select payload from notification`, `"comment":"qaytarish izohi"`, `"number":"T-1"`)
	jsonOpens(crypt.AuditDetailsValue, `select details from audit_log where action = 'FILE_DOWNLOADED'`, `"name":"shartnoma.pdf"`)
	// SQL still reads the readable parts of the logs (the overdue job, D8).
	var due string
	pool.QueryRow(ctx, `select old_value ->> 'dueDate' from task_history where action = 'TASK_EDITED'`).Scan(&due)
	if due != "2026-01-01" {
		t.Errorf("history dueDate for SQL: %q", due)
	}

	// The shared file is encrypted once, under a new key; the plain object is gone.
	var key string
	var fileKey *string
	var hash []byte
	pool.QueryRow(ctx, `select storage_key, file_key, sha256 from attachment where id = $1`, att).Scan(&key, &fileKey, &hash)
	var sharing int
	pool.QueryRow(ctx, `select count(*) from attachment where storage_key = $1 and file_key = $2`, key, fileKey).Scan(&sharing)
	if key == "old/1" || fileKey == nil || sharing != 2 {
		t.Fatalf("file row: key %s, file key %v, %d rows share it", key, fileKey, sharing)
	}
	k, err := v.OpenFileKey(*fileKey)
	if err != nil {
		t.Fatal(err)
	}
	body, err := store.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	dec, err := crypt.Decrypt(body, k)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(dec)
	body.Close()
	if err != nil || !bytes.Equal(got, content) {
		t.Errorf("decrypted file: %q %v", got, err)
	}
	h := v.FileHash()
	h.Write(content)
	if !bytes.Equal(hash, h.Sum(nil)) {
		t.Error("sha256 is not the keyed hash")
	}
	if _, err := store.Open(ctx, "old/1"); !errors.Is(err, file.ErrNotStored) {
		t.Errorf("plain object still stored: %v", err)
	}
	var goneKey *string
	pool.QueryRow(ctx, `select file_key from attachment where id = $1`, gone).Scan(&goneKey)
	if goneKey != nil {
		t.Error("a missing object got a file key")
	}

	// The change log (migration 23) starts after the plain data was written, so its only task
	// lines are the conversion's own updates. Their before-images held the plain row: they
	// are sealed too, and open to the originals.
	var lines int
	pool.QueryRow(ctx, `select count(*) from data_change where table_name = 'task'`).Scan(&lines)
	if lines == 0 {
		t.Fatal("the conversion's updates are not in the change log")
	}
	var oldText, newText, oldCustom string
	pool.QueryRow(ctx, `select old_row ->> 'text', new_row ->> 'text', old_row ->> 'custom' from data_change
		 where table_name = 'task' and op = 'UPDATE' order by id limit 1`).Scan(&oldText, &newText, &oldCustom)
	for _, logged := range []string{oldText, newText} {
		if got, err := v.Open(crypt.TaskText, logged); err != nil || got != "Toshkent shahridagi shartnoma [[img:1]]" {
			t.Errorf("change log copy: %q %v", got, err)
		}
	}
	if err := v.OpenJSON(crypt.TaskCustom, oldCustom, &values); err != nil || values["izoh"] != "maxfiy izoh" {
		t.Errorf("change log custom: %v %v", values, err)
	}
	var skipped bool
	pool.QueryRow(ctx, `select exists (select 1 from data_change_skip where table_name = 'data_key')`).Scan(&skipped)
	if !skipped {
		t.Error("data_key is written to the change log")
	}

	// From now on the database refuses plaintext, and the append-only logs are guarded again.
	if _, err := pool.Exec(ctx, `update task set text = 'plain' where id = $1`, task); err == nil {
		t.Error("plain text accepted after the conversion")
	}
	if _, err := pool.Exec(ctx, `update task_history set comment = null`); err == nil {
		t.Error("task_history is no longer append-only")
	}
	var audited int
	pool.QueryRow(ctx, `select count(*) from audit_log where action = 'DATA_ENCRYPTED'`).Scan(&audited)
	if audited != 1 {
		t.Errorf("%d audit lines for the conversion", audited)
	}

	// A second start changes nothing.
	if err := convert.Run(ctx, pool, v, store); err != nil {
		t.Fatal(err)
	}
	after := dump()
	for tb := range before {
		if tb != "auth_session" && before[tb] != after[tb] {
			t.Errorf("second run changed %s", tb)
		}
	}
	// And a wrong master key is refused before anything is touched.
	if _, err := crypt.Load(ctx, pool, []byte(strings.Repeat("x", 32))); !errors.Is(err, crypt.ErrWrongMasterKey) {
		t.Errorf("wrong master key: %v", err)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
