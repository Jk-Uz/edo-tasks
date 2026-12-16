package task

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/httpx"
)

// FileRef is a file as shown on a task or an entry; it downloads from /files/{id}/download.
type FileRef struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Size        int64     `json:"size"`
	ContentType string    `json:"contentType"`
	ScanStatus  string    `json:"scanStatus"`
	UploadedAt  time.Time `json:"uploadedAt"`
	UploadedBy  int64     `json:"uploadedBy"`
	Withdrawn   bool      `json:"withdrawn"`
}

const fileRefColumns = `id, file_name, size, content_type, scan_status, uploaded_at, uploaded_by, withdrawn_at is not null`

func scanFileRef(r pgx.CollectableRow) (f FileRef, err error) {
	err = r.Scan(&f.ID, &f.Name, &f.Size, &f.ContentType, &f.ScanStatus, &f.UploadedAt, &f.UploadedBy, &f.Withdrawn)
	return
}

func uniqueIDs(ids []int64) []int64 {
	out := []int64{}
	for _, id := range ids {
		if id > 0 && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// claimFiles attaches uploads to a task (column task_id) or an entry (entry_id). Each file
// must have been uploaded by uploader and not be attached elsewhere — except to the draft
// being sent. A file belongs to one thing only (BR-066).
func claimFiles(ctx context.Context, tx pgx.Tx, ids []int64, uploader int64, column string, ownerID int64, draftID *int64) error {
	ids = uniqueIDs(ids)
	if len(ids) == 0 {
		return nil
	}
	if column != "task_id" && column != "entry_id" {
		panic("claimFiles: bad column " + column)
	}
	tag, err := tx.Exec(ctx, `
		update attachment set `+column+` = $1, draft_id = null
		 where id = any($2) and uploaded_by = $3 and withdrawn_at is null
		   and task_id is null and entry_id is null and series_id is null
		   and (draft_id is null or draft_id = $4)`, ownerID, ids, uploader, draftID)
	if err != nil {
		return err
	}
	if int(tag.RowsAffected()) != len(ids) {
		return httpx.Invalid("fileIds: a file does not exist, was uploaded by someone else, or is already attached")
	}
	return nil
}

// copyFiles gives the files of one owner to another: a series template gets the first
// instance's basis files, and every next instance gets the template's. The copies share
// the stored bytes. It returns each source file's id with its copy's, so images placed in
// the text can follow (InlineImages).
func copyFiles(ctx context.Context, tx pgx.Tx, fromColumn string, fromID int64, toColumn string, toID int64) (map[int64]int64, error) {
	rows, err := tx.Query(ctx, `select id from attachment where `+fromColumn+` = $1 and withdrawn_at is null order by id`, fromID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, err
	}
	moved := map[int64]int64{}
	for _, id := range ids {
		var copyID int64
		if err := tx.QueryRow(ctx, `
			insert into attachment (`+toColumn+`, file_name, content_type, size, sha256, storage_key, file_key, scan_status, uploaded_by, uploaded_at)
			select $2, file_name, content_type, size, sha256, storage_key, file_key, scan_status, uploaded_by, uploaded_at
			  from attachment where id = $1 returning id`, id, toID).Scan(&copyID); err != nil {
			return nil, err
		}
		moved[id] = copyID
	}
	return moved, nil
}

// Images pasted into a text are kept as markers, [[img:<file id>]], where they stand; the
// image itself is one of the task's own files, with the same checks and visibility as any
// other (FR-052).
var imageMarker = regexp.MustCompile(`\[\[img:(\d+)\]\]`)

// InlineImages lists the file ids a text shows as images, in order.
func InlineImages(text string) []int64 {
	var out []int64
	for _, m := range imageMarker.FindAllStringSubmatch(text, -1) {
		if id, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			out = append(out, id)
		}
	}
	return out
}

// remapImages points a text's image markers at the copies of the files (see copyFiles).
func remapImages(text string, moved map[int64]int64) string {
	return imageMarker.ReplaceAllStringFunc(text, func(m string) string {
		id, _ := strconv.ParseInt(imageMarker.FindStringSubmatch(m)[1], 10, 64)
		if to, ok := moved[id]; ok {
			return "[[img:" + strconv.FormatInt(to, 10) + "]]"
		}
		return m
	})
}

// PlainText is a text for places that cannot show images (lists, Excel, Telegram): each
// image becomes the picture sign.
func PlainText(text string) string { return imageMarker.ReplaceAllString(text, "🖼") }

// summary opens a sealed text and gives its first 200 characters for a list, images as
// the picture sign.
func summary(v *crypt.Vault, f crypt.Field, sealed string) (string, error) {
	text, err := v.Open(f, sealed)
	if err != nil {
		return "", err
	}
	text = PlainText(text)
	if utf8.RuneCountInString(text) > 200 {
		text = string([]rune(text)[:200])
	}
	return text, nil
}

// syncDraftFiles keeps a draft's uploads tied to it, so the cleanup job leaves them alone
// while the draft exists. Files dropped from the draft become unattached again.
func syncDraftFiles(ctx context.Context, tx pgx.Tx, draftID, author int64, ids []int64) error {
	ids = uniqueIDs(ids)
	if _, err := tx.Exec(ctx, `update attachment set draft_id = null where draft_id = $1 and not (id = any($2))`, draftID, ids); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		update attachment set draft_id = $1
		 where id = any($2) and uploaded_by = $3 and withdrawn_at is null
		   and task_id is null and entry_id is null and series_id is null and draft_id is null`, draftID, ids, author)
	return err
}

// taskFiles are a task's own files (its basis).
func (s *Service) taskFiles(ctx context.Context, taskID int64) ([]FileRef, error) {
	rows, err := s.pool.Query(ctx, `select `+fileRefColumns+` from attachment where task_id = $1 and withdrawn_at is null order by id`, taskID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, scanFileRef)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Name, err = s.v.Open(crypt.AttachmentName, list[i].Name); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// entryFiles are the files of the given entries, by entry. A withdrawn file is listed only
// for its author and task givers, like withdrawn text.
func (s *Service) entryFiles(ctx context.Context, p *auth.Principal, entryIDs []int64) (map[int64][]FileRef, error) {
	out := map[int64][]FileRef{}
	if len(entryIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `select entry_id, `+fileRefColumns+` from attachment
		 where entry_id = any($1) and (withdrawn_at is null or uploaded_by = $2 or $3) order by id`,
		entryIDs, p.EmployeeID, access.CanManage(p))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var entry int64
		var f FileRef
		if err := rows.Scan(&entry, &f.ID, &f.Name, &f.Size, &f.ContentType, &f.ScanStatus, &f.UploadedAt, &f.UploadedBy, &f.Withdrawn); err != nil {
			return nil, err
		}
		var err error
		if f.Name, err = s.v.Open(crypt.AttachmentName, f.Name); err != nil {
			return nil, err
		}
		out[entry] = append(out[entry], f)
	}
	return out, rows.Err()
}

// WithdrawFile lets a co-executor take back a file of their own comment while the task is
// open; a person with full access may take back anyone's. The file is marked, not deleted,
// and stays in the history (BR-027).
func (s *Service) WithdrawFile(ctx context.Context, p *auth.Principal, taskID, fileID int64) error {
	return s.act(ctx, p, taskID, false, func(tx pgx.Tx, t *state) error {
		if t.completed || t.closedByMain {
			return conflict("the task is closed; entries are read-only")
		}
		var entryID, executorID int64
		err := tx.QueryRow(ctx, `
			update attachment a set withdrawn_at = now(), withdrawn_by = $3
			  from task_entry n
			 where a.id = $1 and n.id = a.entry_id and n.task_id = $2 and n.kind = $4
			   and (a.uploaded_by = $3 or $5) and a.withdrawn_at is null
			returning n.id, n.executor_id`, fileID, taskID, p.EmployeeID, EntryCoComment, p.FullAccess()).Scan(&entryID, &executorID)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		return addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActFileWithdrawn, &executorID, nil, map[string]any{"fileId": fileID, "entryId": entryID}, "")
	})
}
