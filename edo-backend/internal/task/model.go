// Package task is the heart of the module: sending a task, and reading tasks within the
// reader's visibility.
package task

import (
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

// Distribution types (section 5 of the requirements).
const (
	DistMainWithCo = "MAIN_WITH_CO" // 1-tur: one main executor and co-executors
	DistEqual      = "EQUAL"        // 2-tur: equal executors, each released separately
)

// Executor roles within a task.
const (
	RoleMain  = "MAIN"
	RoleCo    = "CO"
	RoleEqual = "EQUAL"
)

// Recurrence types (section 8.1).
const (
	RecOnce      = "ONCE"
	RecEveryN    = "EVERY_N_DAYS" // daily is N = 1
	RecWeekly    = "WEEKLY"
	RecMonthly   = "MONTHLY"
	RecPermanent = "PERMANENT" // no deadline
)

// Executor statuses. A co-executor has none.
const (
	ExInProgress = "IN_PROGRESS"
	ExSubmitted  = "RESULT_SUBMITTED"
	ExReturned   = "RETURNED"
	ExReleased   = "RELEASED"
	ExRemoved    = "REMOVED"
)

const (
	maxText   = 20000
	dateStyle = "2006-01-02"
)

var manualNumberRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _./-]{0,49}$`)

// ExecutorInput names one executor and their role in the task.
type ExecutorInput struct {
	EmployeeID int64  `json:"employeeId"`
	Role       string `json:"role"`
}

// Input is a task as the giver fills it in. A draft stores the same shape, incomplete.
type Input struct {
	DocTypeID    int64           `json:"docTypeId"`
	TaskTypeID   int64           `json:"taskTypeId"`
	FormID       int64           `json:"formId"`
	Text         string          `json:"text"`
	BasisDocNo   string          `json:"basisDocNo"`
	BasisDocDate *string         `json:"basisDocDate"`
	Custom       map[string]any  `json:"custom"`
	Distribution string          `json:"distribution"`
	Executors    []ExecutorInput `json:"executors"`
	Recurrence   string          `json:"recurrence"`
	// DueDate is the deadline; for a recurring task, the deadline of the first instance.
	DueDate      *string `json:"dueDate"`
	IntervalDays *int    `json:"intervalDays"` // EVERY_N_DAYS
	MonthDay     *int    `json:"monthDay"`     // MONTHLY; default: the day of dueDate
	EndDate      *string `json:"endDate"`      // recurring: no instances after this date
	// Number, when given, replaces the automatic number (BR-007).
	Number *string `json:"number"`
	// FileIDs: the approved basis files, uploaded beforehand through /files.
	FileIDs []int64 `json:"fileIds"`
}

// msg is a business-rule refusal with the message code from the requirements (MSG-xx).
func msg(code string) error {
	return &response.AppError{Status: http.StatusBadRequest, Code: code}
}

func forbidden() error {
	return &response.AppError{Status: http.StatusForbidden, Code: i18n.MsgNoAccess}
}

func parseDate(field string, s *string) (*time.Time, error) {
	if s == nil || *s == "" {
		return nil, nil
	}
	d, err := time.Parse(dateStyle, *s)
	if err != nil {
		return nil, httpx.Invalid("%s must be a date like 2026-12-31", field)
	}
	return &d, nil
}

// checked is an Input after the checks that need no database.
type checked struct {
	Input
	due, end, basisDate *time.Time
	weekday             *int // ISO: 1 = Monday
	monthDay            *int
}

// lastDayOf returns the number of days in d's month.
func lastDayOf(d time.Time) int {
	return time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// check validates everything that does not depend on stored data.
func check(in Input) (*checked, error) {
	c := &checked{Input: in}
	c.Text = strings.TrimSpace(in.Text)
	if c.Text == "" && len(uniqueIDs(in.FileIDs)) == 0 {
		return nil, msg(i18n.MsgTextOrFile) // BR-005: text, or an approved file, or both
	}
	if utf8.RuneCountInString(c.Text) > maxText {
		return nil, httpx.Invalid("text is longer than %d characters", maxText)
	}
	if len(in.BasisDocNo) > 100 {
		return nil, httpx.Invalid("basisDocNo is too long")
	}
	if in.DocTypeID == 0 || in.TaskTypeID == 0 || in.FormID == 0 {
		return nil, httpx.Invalid("docTypeId, taskTypeId and formId are required") // BR-006
	}

	// Executors (BR-006, BR-008, BR-009, BR-011).
	if len(in.Executors) == 0 {
		return nil, msg(i18n.MsgNoExecutor)
	}
	seen := map[int64]bool{}
	count := map[string]int{}
	for _, e := range in.Executors {
		if e.EmployeeID <= 0 {
			return nil, httpx.Invalid("executors: employeeId is required")
		}
		if seen[e.EmployeeID] {
			return nil, httpx.Invalid("executors: employee %d is listed twice", e.EmployeeID)
		}
		seen[e.EmployeeID] = true
		count[e.Role]++
	}
	switch in.Distribution {
	case DistMainWithCo:
		if count[RoleMain] != 1 || count[RoleCo] < 1 || count[RoleMain]+count[RoleCo] != len(in.Executors) {
			return nil, msg(i18n.MsgMainAndCo)
		}
	case DistEqual:
		if count[RoleEqual] != len(in.Executors) {
			return nil, httpx.Invalid("with equal distribution every executor has the role EQUAL")
		}
	default:
		return nil, httpx.Invalid("distribution must be %s or %s", DistMainWithCo, DistEqual)
	}

	// Deadline and recurrence (BR-006, BR-045–BR-050).
	var err error
	if c.due, err = parseDate("dueDate", in.DueDate); err != nil {
		return nil, err
	}
	if c.end, err = parseDate("endDate", in.EndDate); err != nil {
		return nil, err
	}
	if c.basisDate, err = parseDate("basisDocDate", in.BasisDocDate); err != nil {
		return nil, err
	}
	periodic := in.Recurrence == RecEveryN || in.Recurrence == RecWeekly || in.Recurrence == RecMonthly
	switch in.Recurrence {
	case RecPermanent:
		if c.due != nil {
			return nil, httpx.Invalid("a permanent task has no dueDate")
		}
	case RecOnce, RecEveryN, RecWeekly, RecMonthly:
		if c.due == nil {
			return nil, httpx.Invalid("dueDate is required")
		}
	default:
		return nil, httpx.Invalid("recurrence must be ONCE, EVERY_N_DAYS, WEEKLY, MONTHLY or PERMANENT")
	}
	if !periodic && (in.IntervalDays != nil || in.MonthDay != nil || c.end != nil) {
		return nil, httpx.Invalid("intervalDays, monthDay and endDate apply to recurring tasks only")
	}
	if in.Recurrence != RecEveryN && in.IntervalDays != nil {
		return nil, httpx.Invalid("intervalDays applies to EVERY_N_DAYS only")
	}
	if in.Recurrence != RecMonthly && in.MonthDay != nil {
		return nil, httpx.Invalid("monthDay applies to MONTHLY only")
	}
	switch in.Recurrence {
	case RecEveryN:
		if in.IntervalDays == nil || *in.IntervalDays < 1 || *in.IntervalDays > 3650 {
			return nil, httpx.Invalid("intervalDays must be a whole number from 1 to 3650")
		}
	case RecWeekly:
		wd := int(c.due.Weekday())
		if wd == 0 {
			wd = 7
		}
		c.weekday = &wd
	case RecMonthly:
		day := c.due.Day()
		if in.MonthDay != nil {
			day = *in.MonthDay
		}
		if day < 1 || day > 31 {
			return nil, httpx.Invalid("monthDay must be from 1 to 31")
		}
		// The first deadline must be this month's "day": the day itself, or the month's
		// last day when the month is shorter (BR-047).
		if c.due.Day() != min(day, lastDayOf(*c.due)) {
			return nil, httpx.Invalid("dueDate does not fall on monthDay %d", day)
		}
		c.monthDay = &day
	}
	if c.end != nil && c.end.Before(*c.due) {
		return nil, httpx.Invalid("endDate is before dueDate")
	}

	if in.Number != nil {
		n := strings.TrimSpace(*in.Number)
		if n == "" {
			c.Number = nil
		} else if !manualNumberRe.MatchString(n) {
			return nil, httpx.Invalid("number: up to 50 letters, digits, space and - _ . /")
		} else {
			c.Number = &n
		}
	}
	return c, nil
}
