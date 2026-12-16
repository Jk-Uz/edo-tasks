package task

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/db"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
)

// A draft is the task form saved half-filled. It is not a task: it has no number and no
// status, nobody but its author sees it, and it counts nowhere (BR-034).

type Draft struct {
	ID        int64           `json:"id"`
	Payload   json.RawMessage `json:"payload"` // the same shape as Input, possibly incomplete
	CreatedAt time.Time       `json:"createdAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
}

const maxDraftBytes = 256 * 1024

// checkPayload accepts any JSON object of a sane size that has the task's text or at least
// one basis file: everything else may be missing or wrong, but an empty draft is not kept
// (FR-001, MSG-04).
func checkPayload(raw json.RawMessage) error {
	if len(raw) == 0 || len(raw) > maxDraftBytes {
		return httpx.Invalid("payload is required and limited to %d KB", maxDraftBytes/1024)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return httpx.Invalid("payload must be a JSON object")
	}
	var content struct {
		Text    any   `json:"text"`
		FileIDs []any `json:"fileIds"`
	}
	json.Unmarshal(raw, &content) // a wrongly typed field simply counts as empty
	text, _ := content.Text.(string)
	if strings.TrimSpace(text) == "" && len(content.FileIDs) == 0 {
		return msg(i18n.MsgTextOrFile)
	}
	return nil
}

// scanDraft reads a draft row and opens its sealed payload.
func (s *Service) scanDraft(row pgx.Row) (*Draft, error) {
	d := &Draft{}
	var payload string
	err := row.Scan(&d.ID, &payload, &d.CreatedAt, &d.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound() // also when the draft belongs to someone else
	}
	if err != nil {
		return nil, err
	}
	plain, err := s.v.Open(crypt.DraftPayload, payload)
	if err != nil {
		return nil, err
	}
	d.Payload = json.RawMessage(plain)
	return d, nil
}

const draftColumns = `id, payload, created_at, updated_at`

func (s *Service) Drafts(ctx context.Context, p *auth.Principal) ([]*Draft, error) {
	rows, err := s.pool.Query(ctx, `select `+draftColumns+` from task_draft where author_id = $1 order by updated_at desc`, p.EmployeeID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Draft, error) { return s.scanDraft(r) })
}

func (s *Service) Draft(ctx context.Context, p *auth.Principal, id int64) (*Draft, error) {
	return s.scanDraft(s.pool.QueryRow(ctx, `select `+draftColumns+` from task_draft where id = $1 and author_id = $2`, id, p.EmployeeID))
}

// draftFileIDs reads the file ids a draft's payload names; anything unreadable counts as none.
func draftFileIDs(payload json.RawMessage) []int64 {
	var v struct {
		FileIDs []int64 `json:"fileIds"`
	}
	json.Unmarshal(payload, &v)
	return v.FileIDs
}

func (s *Service) CreateDraft(ctx context.Context, p *auth.Principal, payload json.RawMessage) (*Draft, error) {
	if err := checkPayload(payload); err != nil {
		return nil, err
	}
	var d *Draft
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		d, err = s.scanDraft(tx.QueryRow(ctx,
			`insert into task_draft (author_id, payload) values ($1, $2) returning `+draftColumns, p.EmployeeID, s.v.Seal(crypt.DraftPayload, string(payload))))
		if err != nil {
			return err
		}
		return syncDraftFiles(ctx, tx, d.ID, p.EmployeeID, draftFileIDs(payload))
	})
	return d, err
}

func (s *Service) UpdateDraft(ctx context.Context, p *auth.Principal, id int64, payload json.RawMessage) (*Draft, error) {
	if err := checkPayload(payload); err != nil {
		return nil, err
	}
	var d *Draft
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		d, err = s.scanDraft(tx.QueryRow(ctx,
			`update task_draft set payload = $3, updated_at = now() where id = $1 and author_id = $2 returning `+draftColumns,
			id, p.EmployeeID, s.v.Seal(crypt.DraftPayload, string(payload))))
		if err != nil {
			return err
		}
		return syncDraftFiles(ctx, tx, d.ID, p.EmployeeID, draftFileIDs(payload))
	})
	return d, err
}

// DeleteDraft removes the author's own draft; this is the only thing a giver can delete (BR-018).
func (s *Service) DeleteDraft(ctx context.Context, p *auth.Principal, id int64) error {
	tag, err := s.pool.Exec(ctx, `delete from task_draft where id = $1 and author_id = $2`, id, p.EmployeeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.NotFound()
	}
	return nil
}

// SendDraft sends the draft as a task and removes the draft, in one transaction.
func (s *Service) SendDraft(ctx context.Context, p *auth.Principal, id int64, lang string) (*Card, error) {
	d, err := s.Draft(ctx, p, id)
	if err != nil {
		return nil, err
	}
	var in Input
	if err := json.Unmarshal(d.Payload, &in); err != nil {
		return nil, httpx.Invalid("the draft cannot be read as a task: %v", err)
	}
	return s.Send(ctx, p, in, &id, lang)
}
