package server_test

// Files: upload checks, virus scanning, attaching, who may download what, storage back-ends,
// cleanup, the logo and the audit log.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"edo-backend/internal/config"
	"edo-backend/internal/file"
)

// The EICAR test string: harmless, and recognised as a virus by every scanner.
const eicar = `X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`

type fileT struct {
	ID         int64
	Name       string
	Size       int64
	ScanStatus string
	Withdrawn  bool
}

// upload sends one file; returns the status, the envelope and the file.
func upload(a api, path, name string, content []byte) (int, envelope, fileT) {
	a.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, _ := mw.CreateFormFile("file", name)
	part.Write(content)
	mw.Close()
	req, _ := http.NewRequest("POST", a.base+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	var env envelope
	json.NewDecoder(resp.Body).Decode(&env)
	var f fileT
	json.Unmarshal(env.Data, &f)
	return resp.StatusCode, env, f
}

func mustUpload(a api, name, content string) int64 {
	a.t.Helper()
	status, env, f := upload(a, "/files", name, []byte(content))
	if status != 200 {
		a.t.Fatalf("upload %s: %d %s %s", name, status, env.Code, env.Reason)
	}
	return f.ID
}

// fetch downloads a file; returns the status and the bytes.
func fetch(a api, id int64) (int, string) {
	a.t.Helper()
	b, resp := download(a, fmt.Sprintf("/files/%d/download", id), "uz")
	return resp.StatusCode, string(b)
}

func canFetch(t *testing.T, who string, a api, id int64, want bool) {
	t.Helper()
	status, body := fetch(a, id)
	if want && status != 200 {
		t.Errorf("%s cannot download file %d: %d %s", who, id, status, body)
	}
	if !want && status == 200 {
		t.Errorf("%s downloaded file %d without the right to", who, id)
	}
}

func TestFileUploadChecks(t *testing.T) {
	w := newWorld(t)
	g := w.giver
	w.admin.ok("PUT", "/settings/file.max_size_mb", map[string]any{"value": 1}, nil)

	status, env, f := upload(g, "/files", `..\..\Hisobot "yakuniy".PDF`, []byte("%PDF-1.4 test"))
	if status != 200 || f.Name != `Hisobot yakuniy.PDF` || f.Size != 13 || f.ScanStatus != "SKIPPED" {
		t.Fatalf("upload: %d %+v %+v", status, env, f)
	}
	for name, c := range map[string][]byte{
		"script.exe": []byte("MZ"), "page.html": []byte("<script>"), "no-extension": []byte("x"),
		"empty.pdf": {}, "big.pdf": bytes.Repeat([]byte("x"), 1<<20+1),
	} {
		if status, env, _ := upload(g, "/files", name, c); status != 400 || env.Code != "MSG-08" {
			t.Errorf("%s: %d %s, want 400 MSG-08", name, status, env.Code)
		}
	}
	if status, _, _ := upload(api{t: t, c: client(t), base: g.base}, "/files", "a.pdf", []byte("x")); status != 401 {
		t.Errorf("anonymous upload: %d", status)
	}
	// Exactly at the limit is fine; the allowed types follow the setting.
	if status, _, _ := upload(g, "/files", "edge.pdf", bytes.Repeat([]byte("x"), 1<<20)); status != 200 {
		t.Errorf("file of exactly 1 MB: %d", status)
	}
	w.admin.ok("PUT", "/settings/file.allowed_types", map[string]any{"value": []string{"txt"}}, nil)
	if status, _, _ := upload(g, "/files", "doc.pdf", []byte("x")); status != 400 {
		t.Errorf("pdf after the types were narrowed to txt: %d", status)
	}

	// Download is an attachment with the original name, and the browser may not guess its type.
	b, resp := download(g, fmt.Sprintf("/files/%d/download", f.ID), "uz")
	if string(b) != "%PDF-1.4 test" || !strings.HasPrefix(resp.Header.Get("Content-Disposition"), "attachment;") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "Hisobot%20yakuniy.PDF") ||
		resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("download: %q %v", b, resp.Header)
	}
	// An upload not yet attached is its uploader's alone.
	canFetch(t, "another person", w.karimov, f.ID, false)
}

func TestFilesOnTasksAndEntries(t *testing.T) {
	w := newWorld(t)
	g, k, s := w.giver, w.karimov, w.saidov
	ctx := context.Background()

	// A task may be just an approved file, without text (BR-005).
	basis := mustUpload(g, "farmoyish.pdf", "signed order")
	c := w.send(with(w.base(w.karimovID, w.saidovID), "text", "", "fileIds", []int64{basis}))
	var card struct {
		Files []fileT
	}
	g.ok("GET", fmt.Sprintf("/tasks/%d", c.ID), nil, &card)
	if len(card.Files) != 1 || card.Files[0].Name != "farmoyish.pdf" {
		t.Fatalf("basis files on the card: %+v", card.Files)
	}
	g.fails("neither text nor file", "POST", "/tasks", with(w.base(w.karimovID), "text", ""), 400, "MSG-04")
	g.fails("the same file twice", "POST", "/tasks", with(w.base(w.karimovID), "fileIds", []int64{basis}), 400, "ERR-VALIDATION")
	other := mustUpload(k, "begona.pdf", "x")
	g.fails("someone else's upload", "POST", "/tasks", with(w.base(w.karimovID), "fileIds", []int64{other}), 400, "ERR-VALIDATION")

	// Everyone who sees the task gets its basis file; nobody else does.
	canFetch(t, "executor", k, basis, true)
	canFetch(t, "head of vertical A", w.headA, basis, true)
	canFetch(t, "executor of other tasks", w.qodirov, basis, false)
	canFetch(t, "administrator", w.admin, basis, false)

	// A result may be just a file (BR-019); the other equal executor may not download it (BR-055).
	res := mustUpload(k, "natija.xlsx", "karimov result")
	k.ok("POST", fmt.Sprintf("/tasks/%d/result", c.ID), map[string]any{"fileIds": []int64{res}}, nil)
	k.fails("empty result", "POST", fmt.Sprintf("/tasks/%d/entries", c.ID), map[string]any{"text": ""}, 400, "MSG-07")
	canFetch(t, "its author", k, res, true)
	canFetch(t, "the giver", g, res, true)
	canFetch(t, "head of Karimov's vertical", w.headA, res, true)
	canFetch(t, "head of the other vertical", w.headB, res, false)
	canFetch(t, "the other equal executor", s, res, false)
	var entries []struct {
		Kind  string
		Files []fileT
	}
	s.ok("GET", fmt.Sprintf("/tasks/%d/entries", c.ID), nil, &entries)
	if len(entries) != 0 {
		t.Fatalf("Saidov sees Karimov's result: %+v", entries)
	}
	g.ok("GET", fmt.Sprintf("/tasks/%d/entries", c.ID), nil, &entries)
	if len(entries) != 1 || len(entries[0].Files) != 1 || entries[0].Files[0].Name != "natija.xlsx" {
		t.Fatalf("the giver's view of the result: %+v", entries)
	}
	// An attached file cannot be attached again elsewhere.
	k.fails("reuse an attached file", "POST", fmt.Sprintf("/tasks/%d/entries", c.ID), map[string]any{"fileIds": []int64{res}}, 400, "ERR-VALIDATION")

	// 1-tur: a co-executor's files go to the main executor; the co-executor may take one back while open (BR-027).
	t2 := w.send(with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{
		map[string]any{"employeeId": w.karimovID, "role": "MAIN"}, map[string]any{"employeeId": w.saidovID, "role": "CO"}})).ID
	keep := mustUpload(s, "jadval.xlsx", "keep")
	drop := mustUpload(s, "xato.xlsx", "drop")
	s.ok("POST", fmt.Sprintf("/tasks/%d/entries", t2), map[string]any{"text": "Ma'lumot", "fileIds": []int64{keep, drop}}, nil)
	canFetch(t, "the main executor", k, keep, true)
	k.fails("someone else takes the file back", "DELETE", fmt.Sprintf("/tasks/%d/files/%d", t2, drop), nil, 404, "ERR-NOT-FOUND")
	s.ok("DELETE", fmt.Sprintf("/tasks/%d/files/%d", t2, drop), nil, nil)
	canFetch(t, "the main executor, after it was taken back", k, drop, false)
	canFetch(t, "its author, after taking it back", s, drop, true)
	canFetch(t, "the giver, after it was taken back", g, drop, true)
	k.ok("GET", fmt.Sprintf("/tasks/%d/entries", t2), nil, &entries)
	if len(entries) != 1 || len(entries[0].Files) != 1 || entries[0].Files[0].ID != keep {
		t.Fatalf("the main executor's view after the withdrawal: %+v", entries)
	}
	// Once the main executor closes the task, the co-executor's files are read-only (BR-025).
	k.ok("POST", fmt.Sprintf("/tasks/%d/result", t2), map[string]any{"text": "Tayyor", "confirmClose": true}, nil)
	s.fails("take a file back after closing", "DELETE", fmt.Sprintf("/tasks/%d/files/%d", t2, keep), nil, 409, "ERR-CONFLICT")

	// Drafts keep their files; sending moves them to the task.
	draftFile := mustUpload(g, "loyiha.docx", "draft")
	var d idOnly
	g.ok("POST", "/task-drafts", map[string]any{"payload": map[string]any{"fileIds": []int64{draftFile}}}, &d)
	var owner *int64
	w.e.pool.QueryRow(ctx, `select draft_id from attachment where id = $1`, draftFile).Scan(&owner)
	if owner == nil || *owner != d.ID {
		t.Fatalf("draft file not tied to the draft: %v", owner)
	}
	g.ok("PUT", fmt.Sprintf("/task-drafts/%d", d.ID), map[string]any{"payload": with(w.base(w.karimovID), "fileIds", []int64{draftFile})}, nil)
	var sent struct {
		ID    int64
		Files []fileT
	}
	g.ok("POST", fmt.Sprintf("/task-drafts/%d/send", d.ID), nil, &sent)
	if len(sent.Files) != 1 || sent.Files[0].ID != draftFile {
		t.Fatalf("files of the task sent from a draft: %+v", sent.Files)
	}

	// A recurring task's next instance gets the same basis files.
	rec := mustUpload(g, "shablon.pdf", "template")
	first := w.send(with(w.base(w.karimovID), "recurrence", "WEEKLY", "fileIds", []int64{rec}))
	w.finish(first.ID, k, w.karimovID)
	var nextID int64
	w.e.pool.QueryRow(ctx, `select id from task where series_id = $1 and series_seq = 2`, *first.SeriesID).Scan(&nextID)
	g.ok("GET", fmt.Sprintf("/tasks/%d", nextID), nil, &card)
	if len(card.Files) != 1 || card.Files[0].Name != "shablon.pdf" {
		t.Fatalf("next instance's files: %+v", card.Files)
	}
	if status, body := fetch(k, card.Files[0].ID); status != 200 || body != "template" {
		t.Fatalf("next instance's file: %d %q", status, body)
	}

	// Every download is in the audit log; so is every refusal.
	var downloads, denied int
	w.e.pool.QueryRow(ctx, `select count(*) filter (where action = 'FILE_DOWNLOADED'), count(*) filter (where action = 'ACCESS_DENIED' and object_type = 'file') from audit_log`).Scan(&downloads, &denied)
	if downloads != 9 || denied != 5 { // one line for each download and each refusal above
		t.Errorf("audit: %d downloads, %d refusals logged", downloads, denied)
	}
}

// fakeClamd speaks clamd's INSTREAM protocol and flags the EICAR string. While down, it refuses connections.
type fakeClamd struct {
	ln   net.Listener
	mu   sync.Mutex
	down bool
	seen int
}

func newFakeClamd(t *testing.T) *fakeClamd {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeClamd{ln: ln}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	return f
}

func (f *fakeClamd) serve(conn net.Conn) {
	defer conn.Close()
	f.mu.Lock()
	down := f.down
	f.seen++
	f.mu.Unlock()
	if down {
		return
	}
	cmd := make([]byte, len("zINSTREAM\x00"))
	if _, err := io.ReadFull(conn, cmd); err != nil || string(cmd) != "zINSTREAM\x00" {
		conn.Write([]byte("UNKNOWN COMMAND\x00"))
		return
	}
	var data bytes.Buffer
	size := make([]byte, 4)
	for {
		if _, err := io.ReadFull(conn, size); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(size)
		if n == 0 {
			break
		}
		io.CopyN(&data, conn, int64(n))
	}
	if bytes.Contains(data.Bytes(), []byte("EICAR-STANDARD-ANTIVIRUS-TEST-FILE")) {
		conn.Write([]byte("stream: Win.Test.EICAR_HDB-1 FOUND\x00"))
		return
	}
	conn.Write([]byte("stream: OK\x00"))
}

func TestVirusScanning(t *testing.T) {
	clamd := newFakeClamd(t)
	e := setup(t, func(e *env) { e.scanner = &file.ClamAV{Addr: clamd.ln.Addr().String(), Timeout: 5 * time.Second} })
	a := asAdmin(t, e)
	ctx := context.Background()

	status, _, clean := upload(a, "/files", "toza.pdf", []byte("clean content"))
	if status != 200 || clean.ScanStatus != "CLEAN" {
		t.Fatalf("clean file: %d %+v", status, clean)
	}
	// Infected: refused, never stored, and logged.
	status, env, _ := upload(a, "/files", "virus.pdf", []byte(eicar))
	var rows int
	e.pool.QueryRow(ctx, `select count(*) from attachment`).Scan(&rows)
	if status != 400 || env.Code != "MSG-08" || rows != 1 || !strings.Contains(auditActions(t, e), "FILE_REJECTED") {
		t.Fatalf("infected file: %d %s, %d rows stored, audit %s", status, env.Code, rows, auditActions(t, e))
	}

	// Scanner down: the file is kept but cannot be downloaded until a later scan clears it.
	clamd.mu.Lock()
	clamd.down = true
	clamd.mu.Unlock()
	_, _, pending := upload(a, "/files", "keyin.pdf", []byte("checked later"))
	_, _, pendingBad := upload(a, "/files", "keyin-virus.pdf", []byte(eicar))
	if pending.ScanStatus != "PENDING" || pendingBad.ScanStatus != "PENDING" {
		t.Fatalf("uploads while the scanner is down: %+v %+v", pending, pendingBad)
	}
	if status, body := fetch(a, pending.ID); status != 409 || !strings.Contains(body, "FILE-PENDING") {
		t.Fatalf("download of an unscanned file: %d %s", status, body)
	}
	clamd.mu.Lock()
	clamd.down = false
	clamd.mu.Unlock()
	if err := e.files.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	if status, body := fetch(a, pending.ID); status != 200 || body != "checked later" {
		t.Fatalf("after the rescan: %d %q", status, body)
	}
	// A late find is withdrawn and its bytes removed; the record stays.
	var scan string
	var withdrawn bool
	e.pool.QueryRow(ctx, `select scan_status, withdrawn_at is not null from attachment where id = $1`, pendingBad.ID).Scan(&scan, &withdrawn)
	if scan != "INFECTED" || !withdrawn {
		t.Fatalf("late-detected virus: %s withdrawn=%v", scan, withdrawn)
	}
	if status, _ := fetch(a, pendingBad.ID); status == 200 {
		t.Fatal("an infected file could be downloaded")
	}
}

func TestUnattachedFilesAreCleanedUp(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	ctx := context.Background()
	old := mustUpload(a, "eski.pdf", "old")
	fresh := mustUpload(a, "yangi.pdf", "new")
	e.pool.Exec(ctx, `update attachment set uploaded_at = now() - interval '2 days' where id = $1`, old)
	var key string
	e.pool.QueryRow(ctx, `select storage_key from attachment where id = $1`, old).Scan(&key)
	if err := e.files.Maintain(ctx); err != nil {
		t.Fatal(err)
	}
	var left []int64
	rows, _ := e.pool.Query(ctx, `select id from attachment order by id`)
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		left = append(left, id)
	}
	if len(left) != 1 || left[0] != fresh {
		t.Fatalf("files left after cleanup: %v (old %d, fresh %d)", left, old, fresh)
	}
	if _, err := e.store.Open(ctx, key); err == nil {
		t.Fatal("the old file's bytes were not removed")
	}
}

// fakeS3 is enough of the S3 API for PUT, GET and DELETE of objects.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=test-key/") {
		w.WriteHeader(403)
		return
	}
	switch r.Method {
	case "PUT":
		b, _ := io.ReadAll(r.Body)
		f.objects[r.URL.Path] = b
	case "GET":
		if r.URL.Query().Get("list-type") == "2" { // the bucket check at start
			io.WriteString(w, `<ListBucketResult><KeyCount>0</KeyCount><IsTruncated>false</IsTruncated></ListBucketResult>`)
			return
		}
		b, ok := f.objects[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
			return
		}
		w.Write(b)
	case "DELETE":
		delete(f.objects, r.URL.Path)
		w.WriteHeader(204)
	}
}

func TestS3Storage(t *testing.T) {
	fake := &fakeS3{objects: map[string][]byte{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	store, err := file.NewStorage(context.Background(), config.Files{Storage: "s3", S3: config.S3{
		Endpoint: srv.URL, Bucket: "urbanlab-edo-files", Prefix: "demo", AccessKey: "test-key", SecretKey: "test-secret", PathStyle: true}})
	if err != nil {
		t.Fatal(err)
	}
	e := setup(t, func(e *env) { e.store = store })
	a := asAdmin(t, e)

	id := mustUpload(a, "s3.pdf", "stored in s3")
	fake.mu.Lock()
	var path string
	for p := range fake.objects {
		path = p
	}
	fake.mu.Unlock()
	if !strings.HasPrefix(path, "/urbanlab-edo-files/demo/") || len(fake.objects) != 1 {
		t.Fatalf("object written to %q (%d objects)", path, len(fake.objects))
	}
	if status, body := fetch(a, id); status != 200 || body != "stored in s3" {
		t.Fatalf("download from S3: %d %q", status, body)
	}
	if _, err := store.Open(context.Background(), "2026/01/missing"); err != file.ErrNotStored {
		t.Fatalf("missing object: %v", err)
	}
}

func TestLogoAndAuditLog(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	anon := api{t: t, c: client(t), base: a.base}

	png := []byte("\x89PNG\r\n\x1a\n fake image")
	if status, _, _ := upload(a, "/settings/branding/logo", "logo.gif", png); status != 400 {
		t.Errorf("logo in a type that is not allowed: %d", status)
	}
	if status, env, _ := upload(a, "/settings/branding/logo", "logo.png", png); status != 200 {
		t.Fatalf("logo upload: %d %+v", status, env)
	}
	var b struct{ LogoURL string }
	anon.ok("GET", "/public/branding", nil, &b)
	if !strings.HasPrefix(b.LogoURL, "/api/v1/public/logo?v=") {
		t.Fatalf("branding: %+v", b)
	}
	body, resp := download(anon, "/public/logo", "uz")
	if resp.StatusCode != 200 || !bytes.Equal(body, png) || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("public logo: %d %v", resp.StatusCode, resp.Header)
	}
	// The logo is not an orphan for the cleanup.
	e.pool.Exec(context.Background(), `update attachment set uploaded_at = now() - interval '5 days'`)
	e.files.Maintain(context.Background())
	if _, resp := download(anon, "/public/logo", "uz"); resp.StatusCode != 200 {
		t.Fatal("the cleanup removed the logo")
	}
	a.ok("DELETE", "/settings/branding/logo", nil, nil)
	if _, resp := download(anon, "/public/logo", "uz"); resp.StatusCode != 404 {
		t.Fatalf("logo after removal: %d", resp.StatusCode)
	}
	w := api{t: t, c: client(t), base: a.base}
	w.fails("anonymous logo upload", "DELETE", "/settings/branding/logo", nil, 401, "AUTH-NO-SESSION")

	// The audit log: newest first, filterable, administrators only.
	var lines []struct {
		Action string
		Actor  *string
	}
	a.ok("GET", "/audit-log?size=3", nil, &lines)
	if len(lines) != 3 || lines[0].Action != "SETTING_CHANGED" || lines[0].Actor == nil {
		t.Fatalf("audit log: %+v", lines)
	}
	a.ok("GET", "/audit-log?action=LOGIN", nil, &lines)
	if len(lines) != 1 || lines[0].Action != "LOGIN" {
		t.Fatalf("filtered audit log: %+v", lines)
	}
	a.ok("GET", "/audit-log?from=2000-01-01&to=2000-01-02", nil, &lines)
	if len(lines) != 0 {
		t.Fatalf("audit log in an empty period: %+v", lines)
	}
	var actions []string
	a.ok("GET", "/audit-log/actions", nil, &actions)
	if len(actions) < 3 {
		t.Fatalf("actions: %v", actions)
	}
	a.fails("bad date", "GET", "/audit-log?from=yesterday", nil, 400, "ERR-VALIDATION")
	signInAs(t, e, e.login, e.password) // another LOGIN line, by the administrator again
	var unit idOnly
	a.ok("POST", "/org-units", map[string]any{"name": name("Blok"), "block": true}, &unit)
	x := addPerson(t, a, "X", "CONTROLLER", unit.ID)
	signInAs(t, e, x.Login, "").fails("a giver reads the audit log", "GET", "/audit-log", nil, 403, "AUTH-FORBIDDEN")
}
