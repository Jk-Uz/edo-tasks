package file

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
	"edo-backend/internal/task"
)

// Scan states. Only CLEAN and SKIPPED (no scanner configured) can be downloaded; an
// infected file is refused at upload and never stored.
const (
	ScanPending = "PENDING" // the scanner was unreachable; the cleanup job retries
	ScanClean   = "CLEAN"
	ScanSkipped = "SKIPPED"
)

// unattachedFor is how long an upload may wait to be attached before it is removed.
const unattachedFor = 24 * time.Hour

// Logo limits: a small image for the header and the login page.
var logoTypes = []string{"png", "jpg", "jpeg", "webp"}

const logoMaxBytes = 2 << 20

// File describes a stored file.
type File struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	ContentType string    `json:"contentType"`
	Size        int64     `json:"size"`
	ScanStatus  string    `json:"scanStatus"`
	UploadedAt  time.Time `json:"uploadedAt"`
}

type Service struct {
	pool    *pgxpool.Pool
	store   Storage
	scanner Scanner // nil: no scanning
	audit   *history.Audit
	v       *crypt.Vault
}

func NewService(pool *pgxpool.Pool, store Storage, scanner Scanner, audit *history.Audit, v *crypt.Vault) *Service {
	return &Service{pool: pool, store: store, scanner: scanner, audit: audit, v: v}
}

// Store is the service's storage, for the one-time conversion of the stored files.
func (s *Service) Store() Storage { return s.store }

// openStored returns the plain bytes of a stored object; fileKey is its sealed key
// (attachment.file_key). Every stored file is encrypted (D32).
func (s *Service) openStored(ctx context.Context, key string, fileKey *string) (io.ReadCloser, error) {
	if fileKey == nil {
		return nil, fmt.Errorf("file %s has no file key: the stored files were not converted", key)
	}
	k, err := s.v.OpenFileKey(*fileKey)
	if err != nil {
		return nil, err
	}
	body, err := s.store.Open(ctx, key)
	if err != nil {
		return nil, err
	}
	plain, err := crypt.Decrypt(body, k)
	if err != nil {
		body.Close()
		return nil, err
	}
	return readCloser{plain, body}, nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

// PutEncrypted encrypts the plain file in r (size bytes) under a new file key and stores
// it under key. It returns the sealed file key for attachment.file_key. The conversion of
// older files uses it too.
func PutEncrypted(ctx context.Context, store Storage, v *crypt.Vault, key string, r io.Reader, contentType string) (string, error) {
	k, sealed := v.NewFileKey()
	enc, err := os.CreateTemp("", "edo-encrypted-*")
	if err != nil {
		return "", err
	}
	defer func() { enc.Close(); os.Remove(enc.Name()) }()
	if err := crypt.Encrypt(enc, r, k); err != nil {
		return "", err
	}
	size, err := enc.Seek(0, io.SeekCurrent)
	if err != nil {
		return "", err
	}
	if _, err := enc.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	if err := store.Put(ctx, key, enc, size, contentType); err != nil {
		return "", err
	}
	return sealed, nil
}

func rejected() error {
	return &response.AppError{Status: http.StatusBadRequest, Code: i18n.MsgFileRejected} // MSG-08
}

// cleanName keeps the last path element, without control characters, at most 200 characters.
func cleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '"' {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	for utf8.RuneCountInString(name) > 200 {
		ext := filepath.Ext(name)
		runes := []rune(strings.TrimSuffix(name, ext))
		name = string(runes[:len(runes)-1]) + ext
	}
	return name
}

func extension(name string) string {
	return strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))
}

// NewKey makes a storage key: yyyy/mm/random, never the person's file name.
func NewKey() string { return newKey() }

func newKey() string {
	b := make([]byte, 16)
	rand.Read(b)
	return time.Now().UTC().Format("2006/01/") + hex.EncodeToString(b)
}

// limits reads the size and type limits the administrator set.
func (s *Service) limits(ctx context.Context) (maxBytes int64, types []string, err error) {
	var mb int
	var raw []byte
	err = s.pool.QueryRow(ctx, `
		select coalesce((select (value #>> '{}')::int from system_setting where key = 'file.max_size_mb'), 50),
		       coalesce((select value from system_setting where key = 'file.allowed_types'), '[]'::jsonb)`).Scan(&mb, &raw)
	if err != nil {
		return 0, nil, err
	}
	json.Unmarshal(raw, &types)
	return int64(mb) << 20, types, nil
}

// Upload stores a file that is not attached to anything yet; the task, result or comment
// it belongs to claims it later. The file is checked before it is stored: type by
// extension, size, and a virus scan when a scanner is configured (BR-066, MSG-08).
func (s *Service) Upload(ctx context.Context, p *auth.Principal, name string, r io.Reader) (*File, error) {
	maxBytes, types, err := s.limits(ctx)
	if err != nil {
		return nil, err
	}
	return s.store1(ctx, p, name, r, maxBytes, types)
}

func (s *Service) store1(ctx context.Context, p *auth.Principal, name string, r io.Reader, maxBytes int64, types []string) (*File, error) {
	name = cleanName(name)
	ext := extension(name)
	allowed := false
	for _, t := range types {
		allowed = allowed || t == ext
	}
	if name == "" || ext == "" || !allowed {
		return nil, rejected()
	}

	// Into a temporary file first: size, checksum and scan are known before anything is stored.
	tmp, err := os.CreateTemp("", "edo-upload-*")
	if err != nil {
		return nil, err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	sum := s.v.FileHash() // keyed, so the database can't confirm a known document (D21)
	size, err := io.Copy(io.MultiWriter(tmp, sum), io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, httpx.Invalid("the upload was interrupted")
	}
	if size == 0 || size > maxBytes {
		return nil, rejected()
	}

	head := make([]byte, 512)
	tmp.Seek(0, io.SeekStart)
	n, _ := io.ReadFull(tmp, head)
	contentType := mime.TypeByExtension("." + ext)
	if contentType == "" {
		contentType = http.DetectContentType(head[:n])
	}

	status := ScanSkipped
	if s.scanner != nil {
		tmp.Seek(0, io.SeekStart)
		infected, signature, err := s.scanner.Scan(ctx, tmp)
		switch {
		case err != nil:
			slog.WarnContext(ctx, "virus scan unavailable; file kept pending", "err", err)
			status = ScanPending
		case infected:
			s.audit.Write(ctx, history.Entry{ActorID: &p.EmployeeID, Action: history.ActionFileRejected,
				ObjectType: "file", Details: s.nameDetails(name, map[string]any{"signature": signature})})
			return nil, rejected()
		default:
			status = ScanClean
		}
	}

	key := newKey()
	tmp.Seek(0, io.SeekStart)
	fileKey, err := PutEncrypted(ctx, s.store, s.v, key, tmp, contentType)
	if err != nil {
		return nil, fmt.Errorf("file storage: %w", err)
	}
	f := &File{Name: name, ContentType: contentType, Size: size, ScanStatus: status}
	err = s.pool.QueryRow(ctx,
		`insert into attachment (file_name, content_type, size, sha256, storage_key, file_key, scan_status, uploaded_by)
		 values ($1, $2, $3, $4, $5, $6, $7, $8) returning id, uploaded_at`,
		s.v.Seal(crypt.AttachmentName, name), contentType, size, sum.Sum(nil), key, fileKey, status, p.EmployeeID).Scan(&f.ID, &f.UploadedAt)
	if err != nil {
		s.store.Delete(ctx, key)
		return nil, err
	}
	return f, nil
}

// stored is a file row as Download needs it.
type stored struct {
	File
	key        string
	fileKey    *string
	uploadedBy int64
	taskID     *int64
	entryID    *int64
	entryTask  *int64
	withdrawn  bool
	owned      bool // attached to anything at all
}

// Download opens a file the reader may see:
//
//	a task's own file           — whoever sees the task
//	a file on a result/comment  — whoever may read that entry (BR-055, BR-057)
//	a withdrawn file            — its author and task givers
//	not yet attached, or a draft's — only the person who uploaded it
//
// A refusal is written to the audit log, as is every download (section 12.2).
func (s *Service) Download(ctx context.Context, p *auth.Principal, id int64) (*File, io.ReadCloser, error) {
	f := &stored{}
	err := s.pool.QueryRow(ctx, `
		select a.id, a.file_name, a.content_type, a.size, a.scan_status, a.uploaded_at, a.storage_key, a.file_key, a.uploaded_by,
		       a.task_id, a.entry_id, n.task_id, a.withdrawn_at is not null,
		       num_nonnulls(a.task_id, a.entry_id, a.draft_id, a.series_id) > 0
		  from attachment a left join task_entry n on n.id = a.entry_id
		 where a.id = $1`, id).Scan(&f.ID, &f.Name, &f.ContentType, &f.Size, &f.ScanStatus, &f.UploadedAt, &f.key, &f.fileKey,
		&f.uploadedBy, &f.taskID, &f.entryID, &f.entryTask, &f.withdrawn, &f.owned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, httpx.NotFound()
	}
	if err != nil {
		return nil, nil, err
	}
	if f.Name, err = s.v.Open(crypt.AttachmentName, f.Name); err != nil {
		return nil, nil, err
	}
	ok, err := s.mayRead(ctx, p, f)
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		s.audit.Write(ctx, history.Entry{ActorID: &p.EmployeeID, Action: history.ActionAccessDenied, ObjectType: "file", ObjectID: fmt.Sprint(id)})
		return nil, nil, &response.AppError{Status: http.StatusForbidden, Code: i18n.MsgNoAccess}
	}
	if f.ScanStatus != ScanClean && f.ScanStatus != ScanSkipped {
		return nil, nil, &response.AppError{Status: http.StatusConflict, Code: i18n.CodeFilePending}
	}
	body, err := s.openStored(ctx, f.key, f.fileKey)
	if err != nil {
		return nil, nil, fmt.Errorf("file %d: %w", id, err)
	}
	s.audit.Write(ctx, history.Entry{ActorID: &p.EmployeeID, Action: history.ActionFileDownloaded, ObjectType: "file", ObjectID: fmt.Sprint(id),
		Details: s.nameDetails(f.Name, nil)})
	return &f.File, body, nil
}

func (s *Service) mayRead(ctx context.Context, p *auth.Principal, f *stored) (bool, error) {
	if !f.owned || (f.taskID == nil && f.entryID == nil) {
		return f.uploadedBy == p.EmployeeID, nil // unattached, a draft's, or a series template
	}
	taskID := f.taskID
	if taskID == nil {
		taskID = f.entryTask
	}
	args := []any{*taskID}
	cond := access.TaskCondition(p, "t", &args)
	var ok bool
	if err := s.pool.QueryRow(ctx, `select `+cond+` from task t where t.id = $1`, args...).Scan(&ok); err != nil || !ok {
		return false, err
	}
	if f.withdrawn && f.uploadedBy != p.EmployeeID && !access.CanManage(p) {
		return false, nil
	}
	if f.entryID == nil {
		return true, nil
	}
	args = []any{*f.entryID}
	visible, _ := task.EntryCondition(p, &args)
	err := s.pool.QueryRow(ctx, `select exists (select 1 from task_entry n left join task_executor x on x.id = n.executor_id
		where n.id = $1 and (`+visible+`))`, args...).Scan(&ok)
	return ok, err
}

// ---------- logo ----------

const logoSetting = "branding.logo_file_id"

// SetLogo stores a new logo image and makes it the installation's logo.
func (s *Service) SetLogo(ctx context.Context, p *auth.Principal, name string, r io.Reader) (*File, error) {
	f, err := s.store1(ctx, p, name, r, logoMaxBytes, logoTypes)
	if err != nil {
		return nil, err
	}
	if err := s.setLogoID(ctx, p, &f.ID); err != nil {
		return nil, err
	}
	return f, nil
}

func (s *Service) RemoveLogo(ctx context.Context, p *auth.Principal) error {
	return s.setLogoID(ctx, p, nil)
}

func (s *Service) setLogoID(ctx context.Context, p *auth.Principal, id *int64) error {
	var err error
	if id == nil {
		_, err = s.pool.Exec(ctx, `delete from system_setting where key = $1`, logoSetting)
	} else {
		_, err = s.pool.Exec(ctx,
			`insert into system_setting (key, value, updated_by) values ($1, to_jsonb($2::bigint), $3)
			 on conflict (key) do update set value = excluded.value, updated_by = excluded.updated_by, updated_at = now()`,
			logoSetting, *id, p.EmployeeID)
	}
	if err == nil {
		s.audit.Write(ctx, history.Entry{ActorID: &p.EmployeeID, Action: history.ActionSettingChanged, ObjectType: "system_setting", ObjectID: logoSetting})
	}
	return err
}

// Logo opens the current logo, for the public login page. nil when there is none.
func (s *Service) Logo(ctx context.Context) (*File, io.ReadCloser, error) {
	f := &File{}
	var key string
	var fileKey *string
	err := s.pool.QueryRow(ctx, `
		select a.id, a.file_name, a.content_type, a.size, a.storage_key, a.file_key from attachment a
		 where a.id = (select (value #>> '{}')::bigint from system_setting where key = $1)
		   and a.scan_status in ('CLEAN', 'SKIPPED')`, logoSetting).Scan(&f.ID, &f.Name, &f.ContentType, &f.Size, &key, &fileKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if f.Name, err = s.v.Open(crypt.AttachmentName, f.Name); err != nil {
		return nil, nil, err
	}
	body, err := s.openStored(ctx, key, fileKey)
	return f, body, err
}

// ---------- housekeeping ----------

// Maintain is run by the job runner: it retries scans that could not be done, and removes
// uploads nobody attached within a day (they are not part of any record yet).
func (s *Service) Maintain(ctx context.Context) error {
	if s.scanner != nil {
		if err := s.rescan(ctx); err != nil {
			return err
		}
	}
	rows, err := s.pool.Query(ctx, `
		delete from attachment a
		 where a.task_id is null and a.entry_id is null and a.draft_id is null and a.series_id is null
		   and a.uploaded_at < now() - $1::interval
		   and a.id is distinct from (select (value #>> '{}')::bigint from system_setting where key = $2)
		returning a.storage_key`, unattachedFor.String(), logoSetting)
	if err != nil {
		return err
	}
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, k := range keys {
		var shared bool
		if err := s.pool.QueryRow(ctx, `select exists (select 1 from attachment where storage_key = $1)`, k).Scan(&shared); err != nil {
			return err
		}
		if !shared {
			if err := s.store.Delete(ctx, k); err != nil {
				slog.WarnContext(ctx, "removing an unattached file failed", "err", err)
			}
		}
	}
	return nil
}

// rescan scans files left pending. An infected one is withdrawn — it may already be
// attached to a record, which must stay intact (BR-066) — and its bytes are deleted.
func (s *Service) rescan(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `select storage_key, min(file_key) from attachment where scan_status = 'PENDING' group by storage_key limit 20`)
	if err != nil {
		return err
	}
	type pending struct {
		key     string
		fileKey *string
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (x pending, err error) {
		err = r.Scan(&x.key, &x.fileKey)
		return
	})
	if err != nil {
		return err
	}
	for _, x := range list {
		k := x.key
		body, err := s.openStored(ctx, k, x.fileKey) // the scanner reads the plain bytes (D34)
		if err != nil {
			continue
		}
		infected, signature, err := s.scanner.Scan(ctx, body)
		body.Close()
		if err != nil {
			return nil // still unreachable; next time
		}
		if !infected {
			if _, err := s.pool.Exec(ctx, `update attachment set scan_status = 'CLEAN' where storage_key = $1`, k); err != nil {
				return err
			}
			continue
		}
		if _, err := s.pool.Exec(ctx,
			`update attachment set scan_status = 'INFECTED', withdrawn_at = coalesce(withdrawn_at, now()) where storage_key = $1`, k); err != nil {
			return err
		}
		s.store.Delete(ctx, k)
		s.audit.Write(ctx, history.Entry{Action: history.ActionFileRejected, ObjectType: "file", Details: map[string]any{"signature": signature}})
	}
	return nil
}

// nameDetails are audit details with the file's name sealed: a file name is task content
// (D7). The audit log screen opens it again for the administrator.
func (s *Service) nameDetails(name string, details map[string]any) map[string]any {
	if details == nil {
		details = map[string]any{}
	}
	details["name"] = name
	s.v.SealFields(crypt.AuditDetailsValue, details, "name")
	return details
}
