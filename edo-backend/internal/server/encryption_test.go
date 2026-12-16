package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/convert"
	"edo-backend/internal/crypt"
)

// Every piece of task content is written with a marker word; afterwards no row of any
// table and no stored file may contain one, while the API still shows them all
// (docs/data-encryption.md, section 12).
func TestContentIsSealed(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g := w.giver
	markers := []string{}
	mark := func(name string) string {
		m := "qzebra" + name
		markers = append(markers, m)
		return m
	}

	w.admin.ok("POST", "/custom-fields/", map[string]any{"code": "izoh", "label": name("Izoh"), "type": "TEXT"}, nil)
	fileID := mustUpload(g, mark("filename")+".pdf", "%PDF "+mark("filebytes"))
	text, basis, custom := mark("text"), mark("basis"), mark("custom")
	c := w.send(with(w.base(w.karimovID), "text", "Topshiriq "+text+" bajarilsin", "basisDocNo", "Xat "+basis,
		"custom", map[string]any{"izoh": custom}, "fileIds", []int64{fileID}))
	p := fmt.Sprintf("/tasks/%d", c.ID)

	result, comment, reason, edited := mark("result"), mark("return"), mark("reason"), mark("edit")
	w.karimov.ok("POST", p+"/result", map[string]any{"text": result}, nil)
	ex, _ := open(g, c.ID).ex(t, w.karimovID)
	g.ok("POST", fmt.Sprintf("%s/executors/%d/return", p, ex), map[string]any{"comment": comment}, nil)
	g.ok("PATCH", p+"/due-date", map[string]any{"dueDate": day(20), "reason": reason}, nil)
	g.ok("PATCH", p, map[string]any{"text": "Yangi " + edited + " matn", "basisDocNo": "Xat " + basis, "custom": map[string]any{"izoh": custom + "2"}}, nil)
	g.ok("POST", "/task-drafts", map[string]any{"payload": map[string]any{"text": mark("draft")}}, nil)
	w.send(with(w.base(w.saidovID), "text", mark("series"), "recurrence", "WEEKLY"))
	if status, body := fetch(w.karimov, fileID); status != 200 || !strings.Contains(body, "qzebrafilebytes") {
		t.Fatalf("download: %d %q", status, body)
	}

	// No plaintext anywhere in the database: every row of every table, as JSON.
	rows, err := w.e.pool.Query(ctx, `select tablename from pg_tables where schemaname = current_schema()`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		var dump string
		if err := w.e.pool.QueryRow(ctx, `select coalesce(string_agg(to_jsonb(x)::text, ' '), '') from `+pgx.Identifier{table}.Sanitize()+` x`).Scan(&dump); err != nil {
			t.Fatal(err)
		}
		for _, m := range markers {
			if strings.Contains(dump, m) {
				t.Errorf("table %s holds %q in plain text", table, m)
			}
		}
	}
	// Every sealed column holds only sealed values, and the test filled each of them.
	for col := range convert.SealedColumns() {
		table, column, _ := strings.Cut(col, ".")
		var plain, sealed int
		if err := w.e.pool.QueryRow(ctx, fmt.Sprintf(
			`select count(*) filter (where %[1]s not like 'enc:v2:%%'), count(*) filter (where %[1]s like 'enc:v2:%%')
			   from %[2]s where %[1]s <> ''`, pgx.Identifier{column}.Sanitize(), pgx.Identifier{table}.Sanitize())).Scan(&plain, &sealed); err != nil {
			t.Fatal(err)
		}
		if plain != 0 || sealed == 0 {
			t.Errorf("%s: %d plain, %d sealed values", col, plain, sealed)
		}
	}
	// Nor in the file storage.
	var key string
	w.e.pool.QueryRow(ctx, `select storage_key from attachment where id = $1`, fileID).Scan(&key)
	body, err := w.e.store.Open(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(body)
	body.Close()
	if strings.Contains(string(stored), "qzebra") || strings.Contains(string(stored), "%PDF") {
		t.Error("the stored file is not encrypted")
	}
	// The database refuses plaintext, whoever writes it.
	if _, err := w.e.pool.Exec(ctx, `update task set text = 'plain' where id = $1`, c.ID); err == nil || !strings.Contains(err.Error(), "task_text_sealed") {
		t.Errorf("plain text accepted: %v", err)
	}

	// Through the API everything reads as written.
	var card struct {
		Text       string
		BasisDocNo string
		Custom     map[string]any
		Files      []struct{ Name string }
	}
	g.ok("GET", p, nil, &card)
	if card.Text != "Yangi "+edited+" matn" || card.BasisDocNo != "Xat "+basis || card.Custom["izoh"] != custom+"2" ||
		len(card.Files) != 1 || card.Files[0].Name != "qzebrafilename.pdf" {
		t.Errorf("card: %+v", card)
	}
	api := func(a api, path string) string {
		_, env := a.do("GET", path, nil)
		return string(env.Data)
	}
	if h := api(g, p+"/history"); !strings.Contains(h, `"text":"Topshiriq `+text+` bajarilsin"`) || !strings.Contains(h, edited) ||
		!strings.Contains(h, reason) || !strings.Contains(h, comment) {
		t.Errorf("history does not show the content: %s", h)
	}
	if e := api(g, p+"/entries"); !strings.Contains(e, result) || !strings.Contains(e, comment) {
		t.Errorf("entries: %s", e)
	}
	if n := api(w.karimov, "/notifications/"); !strings.Contains(n, reason) || !strings.Contains(n, comment) {
		t.Errorf("notifications: %s", n)
	}
	if a := api(w.admin, "/audit-log?action=FILE_DOWNLOADED"); !strings.Contains(a, "qzebrafilename.pdf") {
		t.Errorf("audit log: %s", a)
	}
	if d := api(g, "/task-drafts"); !strings.Contains(d, "qzebradraft") {
		t.Errorf("drafts: %s", d)
	}
	var items []struct{ Summary string }
	g.ok("GET", "/tasks?q="+url.QueryEscape(edited), nil, &items)
	if len(items) != 1 || items[0].Summary != "Yangi "+edited+" matn" {
		t.Errorf("search by the new text: %+v", items)
	}
	if got := visibleTo(g, "&q="+text); len(got) != 0 {
		t.Errorf("the old text still finds the task: %v", got)
	}
	if got := visibleTo(g, "&q="+basis[:8]); len(got) != 1 {
		t.Errorf("search by the basis document number: %v", got)
	}
}

// A field made filterable after tasks have values for it filters them at once (D20), and
// a field with sealed values cannot be deleted.
func TestCustomFieldIndexFollowsTheFlag(t *testing.T) {
	w := newWorld(t)
	var f struct{ ID int64 }
	w.admin.ok("POST", "/custom-fields/", map[string]any{"code": "hudud", "label": name("Hudud"), "type": "SELECT",
		"options": []any{map[string]any{"code": "tsh", "label": name("Toshkent"), "active": true}}}, &f)
	c := w.send(with(w.base(w.karimovID), "custom", map[string]any{"hudud": "tsh"}))
	w.giver.fails("not filterable yet", "GET", "/tasks?cf.hudud=tsh", nil, 400, "ERR-VALIDATION")
	w.admin.ok("PATCH", fmt.Sprintf("/custom-fields/%d", f.ID), map[string]any{"filterable": true}, nil)
	if got := visibleTo(w.giver, "&cf.hudud=tsh"); len(got) != 1 || got[0] != c.Number {
		t.Errorf("after the field became filterable: %v", got)
	}
	if got := visibleTo(w.giver, "&cf.hudud=boshqa"); len(got) != 0 {
		t.Errorf("another value: %v", got)
	}
	w.admin.fails("delete a field with values", "DELETE", fmt.Sprintf("/custom-fields/%d", f.ID), nil, 409, "ERR-CONFLICT")
	w.admin.ok("PATCH", fmt.Sprintf("/custom-fields/%d", f.ID), map[string]any{"filterable": false}, nil)
	var idx []int64
	w.e.pool.QueryRow(context.Background(), `select custom_index from task where id = $1`, c.ID).Scan(&idx)
	if len(idx) != 0 {
		t.Errorf("index kept after the field stopped being filterable: %v", idx)
	}
}

// Notification payloads keep their readable parts for the templates; only comments and
// reasons are sealed.
func TestNotificationPayloadShape(t *testing.T) {
	w := newWorld(t)
	c := w.send(w.base(w.karimovID))
	w.giver.ok("PATCH", fmt.Sprintf("/tasks/%d/due-date", c.ID), map[string]any{"dueDate": day(30), "reason": "Sabab bor"}, nil)
	var raw []byte
	w.e.pool.QueryRow(context.Background(), `select payload from notification where task_id = $1 and payload ? 'reason'`, c.ID).Scan(&raw)
	var p map[string]any
	json.Unmarshal(raw, &p)
	if p["number"] != c.Number || p["new"] != day(30) || !crypt.IsSealed(fmt.Sprint(p["reason"])) {
		t.Errorf("payload: %s", raw)
	}
}
