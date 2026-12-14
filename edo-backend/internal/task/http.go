package task

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"edo-backend/internal/auth"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts tasks and drafts. Reading is open to everyone signed in — what each
// person gets is decided by visibility; creating is for task givers.
func (h *Handler) Routes(r chi.Router) {
	giver := auth.RequireRole(auth.RoleGiver)

	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Get("/tasks", h.list)
		r.Get("/tasks/{id}", h.card)
		r.Get("/tasks/{id}/history", h.history)
		r.Get("/tasks/{id}/entries", h.entries)

		// Actions. Who may do what is checked per task inside the service.
		r.Post("/tasks/{id}/result", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.SubmitResult(r.Context(), who(r), id, ResultInput{Text: b.Text, StopSeries: b.StopSeries, ConfirmClose: b.ConfirmClose, ConfirmStop: b.ConfirmStop, FileIDs: b.FileIDs, ExecutorID: b.ExecutorID})
		}))
		r.Post("/tasks/{id}/entries", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.AddEntry(r.Context(), who(r), id, b.Text, b.FileIDs, b.ExecutorID)
		}))
		r.Delete("/tasks/{id}/files/{fileId}", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.WithdrawFile(r.Context(), who(r), id, pathID(r, "fileId"))
		}))
		r.Delete("/tasks/{id}/entries/{entryId}", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.WithdrawEntry(r.Context(), who(r), id, pathID(r, "entryId"))
		}))
		r.Post("/tasks/{id}/release", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.ReleaseTask(r.Context(), who(r), id, b.Text, b.FileIDs)
		}))
		r.Post("/tasks/{id}/executors/{executorId}/release", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.Release(r.Context(), who(r), id, pathID(r, "executorId"))
		}))
		r.Post("/tasks/{id}/executors/{executorId}/return", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.Return(r.Context(), who(r), id, pathID(r, "executorId"), b.Comment)
		}))
		r.Post("/tasks/{id}/executors/{executorId}/replace", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.Replace(r.Context(), who(r), id, pathID(r, "executorId"), b.EmployeeID, b.Reason, b.UpdateSeries)
		}))
		r.Post("/tasks/{id}/executors/{executorId}/make-main", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.MakeMain(r.Context(), who(r), id, pathID(r, "executorId"), b.Reason, b.UpdateSeries)
		}))
		r.Post("/tasks/{id}/executors", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.AddExecutor(r.Context(), who(r), id, b.EmployeeID, b.Reason, b.UpdateSeries)
		}))
		// Edit a sent task: everything but the document type, number and recurrence.
		r.Patch("/tasks/{id}", h.update)
		r.Patch("/tasks/{id}/due-date", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.ChangeDueDate(r.Context(), who(r), id, b.DueDate, b.Reason)
		}))
		r.Patch("/tasks/{id}/number", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.ChangeNumber(r.Context(), who(r), id, b.Number, b.Reason)
		}))
		r.Post("/tasks/{id}/reopen", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.Reopen(r.Context(), who(r), id, b.Reason)
		}))
		r.Post("/tasks/{id}/executors/{executorId}/series-decision", h.action(func(r *http.Request, b *actionBody, id int64) error {
			return h.svc.SeriesDecision(r.Context(), who(r), id, pathID(r, "executorId"), b.Approve, b.Comment)
		}))
	})
	r.Group(func(r chi.Router) {
		r.Use(giver)
		r.Get("/series", func(w http.ResponseWriter, r *http.Request) {
			list, err := h.svc.SeriesList(r.Context(), who(r), r.URL.Query().Get("status"))
			httpx.Write(w, r, list, err)
		})
		r.Get("/series/{id}", func(w http.ResponseWriter, r *http.Request) {
			if id, ok := httpx.ID(w, r, "id"); ok {
				sr, err := h.svc.SeriesGet(r.Context(), who(r), id)
				httpx.Write(w, r, sr, err)
			}
		})
		r.Patch("/series/{id}", func(w http.ResponseWriter, r *http.Request) {
			id, ok := httpx.ID(w, r, "id")
			var b actionBody
			if ok && httpx.Decode(w, r, &b) {
				sr, err := h.svc.SetSeriesEnd(r.Context(), who(r), id, b.EndDate)
				httpx.Write(w, r, sr, err)
			}
		})
		r.Post("/series/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
			id, ok := httpx.ID(w, r, "id")
			var b actionBody
			if ok && httpx.Decode(w, r, &b) {
				sr, err := h.svc.StopSeries(r.Context(), who(r), id, b.Reason)
				httpx.Write(w, r, sr, err)
			}
		})
	})
	r.Group(func(r chi.Router) {
		r.Use(giver)
		r.Post("/tasks", h.send)
		r.Get("/task-numbers/preview", h.previewNumber)
		r.Get("/task-drafts", h.drafts)
		r.Post("/task-drafts", h.createDraft)
		r.Get("/task-drafts/{id}", h.draft)
		r.Put("/task-drafts/{id}", h.updateDraft)
		r.Delete("/task-drafts/{id}", h.deleteDraft)
		r.Post("/task-drafts/{id}/send", h.sendDraft)
	})
}

// actionBody carries the fields of every action; each action reads the ones it needs.
type actionBody struct {
	Text         string  `json:"text"`
	StopSeries   bool    `json:"stopSeries"`
	ConfirmClose bool    `json:"confirmClose"`
	ConfirmStop  bool    `json:"confirmStop"`
	Comment      string  `json:"comment"`
	Reason       string  `json:"reason"`
	EmployeeID   int64   `json:"employeeId"`
	UpdateSeries bool    `json:"updateSeries"`
	Approve      bool    `json:"approve"`
	EndDate      *string `json:"endDate"`
	DueDate      string  `json:"dueDate"`
	Number       string  `json:"number"`
	FileIDs      []int64 `json:"fileIds"`
	// ExecutorID: with full access (all four roles), the executor (task_executor id) on whose
	// behalf a result or note is sent; otherwise the caller's own place on the task.
	ExecutorID int64 `json:"executorId"`
}

func pathID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	return id
}

// action wraps a task action: reads the body, runs it, and answers with the updated card
// so the client can redraw without a second request.
func (h *Handler) action(run func(r *http.Request, b *actionBody, taskID int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := httpx.ID(w, r, "id")
		if !ok {
			return
		}
		var b actionBody
		if r.ContentLength != 0 && !httpx.Decode(w, r, &b) {
			return
		}
		if err := run(r, &b, id); err != nil {
			response.Error(w, r, err)
			return
		}
		c, err := h.svc.Card(r.Context(), who(r), id, lang(r))
		httpx.Write(w, r, c, err)
	}
}

func (h *Handler) entries(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	list, err := h.svc.Entries(r.Context(), who(r), id)
	httpx.Write(w, r, list, err)
}

func who(r *http.Request) *auth.Principal { return auth.PrincipalFrom(r.Context()) }
func lang(r *http.Request) string         { return i18n.LangFrom(r.Context()) }

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	f := FilterFromQuery(r)
	page, size := httpx.Page(r)
	items, total, err := h.svc.List(r.Context(), who(r), f, lang(r), page, size)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.Page(w, r, items, &response.Paging{Page: page, Size: size, Total: total})
}

// FilterFromQuery reads the task filter from the address, the same way for the list, the
// dashboard and the reports: status, deadlineGroup, docType, taskType, form, unitId,
// executorId, giverId, from, to (deadline), sentFrom, sentTo, q, needsReassign, mine,
// awaitingReview, responsible, sort, and cf.<code> for custom fields.
func FilterFromQuery(r *http.Request) Filter {
	q := r.URL.Query()
	f := Filter{
		Status: q.Get("status"), DeadlineGroup: q.Get("deadlineGroup"),
		DocTypeID: httpx.QueryID(r, "docType"), TaskTypeID: httpx.QueryID(r, "taskType"), FormID: httpx.QueryID(r, "form"),
		Priority: q.Get("priority"),
		UnitID:   httpx.QueryID(r, "unitId"), ExecutorID: httpx.QueryID(r, "executorId"), GiverID: httpx.QueryID(r, "giverId"),
		DueFrom: q.Get("from"), DueTo: q.Get("to"), SentFrom: q.Get("sentFrom"), SentTo: q.Get("sentTo"), Query: q.Get("q"),
		NeedsReassign: q.Get("needsReassign") == "true", Mine: q.Get("mine") == "true",
		AwaitingReview: q.Get("awaitingReview") == "true",
		Responsible:    q.Get("responsible") == "true", Sort: q.Get("sort"),
	}
	for key, vals := range q {
		if code, ok := strings.CutPrefix(key, "cf."); ok && len(vals) > 0 {
			if f.Custom == nil {
				f.Custom = map[string]string{}
			}
			f.Custom[code] = vals[0]
		}
	}
	return f
}

func (h *Handler) card(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	c, err := h.svc.Card(r.Context(), who(r), id, lang(r))
	httpx.Write(w, r, c, err)
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	lines, err := h.svc.History(r.Context(), who(r), id)
	httpx.Write(w, r, lines, err)
}

func (h *Handler) send(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in) {
		return
	}
	c, err := h.svc.Send(r.Context(), who(r), in, nil, lang(r))
	httpx.Write(w, r, c, err)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in UpdateInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	c, err := h.svc.Update(r.Context(), who(r), id, in, lang(r))
	httpx.Write(w, r, c, err)
}

func (h *Handler) previewNumber(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.PreviewNumber(r.Context(), httpx.QueryID(r, "docTypeId"))
	httpx.Write(w, r, map[string]string{"number": n}, err)
}

func (h *Handler) drafts(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Drafts(r.Context(), who(r))
	httpx.Write(w, r, list, err)
}

type draftBody struct {
	Payload json.RawMessage `json:"payload"`
}

func (h *Handler) createDraft(w http.ResponseWriter, r *http.Request) {
	var b draftBody
	if !httpx.Decode(w, r, &b) {
		return
	}
	d, err := h.svc.CreateDraft(r.Context(), who(r), b.Payload)
	httpx.Write(w, r, d, err)
}

func (h *Handler) draft(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	d, err := h.svc.Draft(r.Context(), who(r), id)
	httpx.Write(w, r, d, err)
}

func (h *Handler) updateDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var b draftBody
	if !ok || !httpx.Decode(w, r, &b) {
		return
	}
	d, err := h.svc.UpdateDraft(r.Context(), who(r), id, b.Payload)
	httpx.Write(w, r, d, err)
}

func (h *Handler) deleteDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	httpx.Write(w, r, true, h.svc.DeleteDraft(r.Context(), who(r), id))
}

func (h *Handler) sendDraft(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	c, err := h.svc.SendDraft(r.Context(), who(r), id, lang(r))
	httpx.Write(w, r, c, err)
}
