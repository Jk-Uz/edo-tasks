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
	RecDaily     = "DAILY"
	RecEveryN    = "EVERY_N_DAYS"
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
	DocTypeID    int64   `json:"docTypeId"`
	TaskTypeID   int64   `json:"taskTypeId"`
	FormID       int64   `json:"formId"`
	Text         string  `json:"text"`
	BasisDocNo   string  `json:"basisDocNo"`
	BasisDocDate *string `json:"basisDocDate"`
	// Priority (muhimlik), optional: HIGH | MEDIUM | LOW; null or "" for none.
	Priority     *string         `json:"priority"`
	Custom       map[string]any  `json:"custom"`
	Distribution string          `json:"distribution"`
	Executors    []ExecutorInput `json:"executors"`
	Recurrence   string          `json:"recurrence"`
	// DueDate is the deadline; for a recurring task, the deadline of the first instance.
	// A recurring task may leave it out: it is then the first date from StartDate that
	// fits the rule (FR-007).
	DueDate      *string `json:"dueDate"`
	StartDate    *string `json:"startDate"`    // recurring: when the series starts; default today
	IntervalDays *int    `json:"intervalDays"` // EVERY_N_DAYS
	Weekday      *int    `json:"weekday"`      // WEEKLY, 1 = Monday ... 7 = Sunday; default: that of dueDate
	MonthDay     *int    `json:"monthDay"`     // MONTHLY, 1-31; default: the day of dueDate
	EndDate      *string `json:"endDate"`      // recurring: no instances after this date
	// Number, when given, replaces the automatic number (BR-007).
	Number *string `json:"number"`
	// FileIDs: the approved basis files, uploaded beforehand through /files.
	FileIDs []int64 `json:"fileIds"`
}

// Task priorities (muhimlik darajasi).
const (
	PriorityHigh   = "HIGH"
	PriorityMedium = "MEDIUM"
	PriorityLow    = "LOW"
)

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
	start               *time.Time
	weekday             *int // ISO: 1 = Monday
	monthDay            *int
}

// lastDayOf returns the number of days in d's month.
func lastDayOf(d time.Time) int {
	return time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// IsPeriodic reports whether a recurrence makes a series of instances.
func IsPeriodic(recurrence string) bool {
	return recurrence == RecDaily || recurrence == RecEveryN || recurrence == RecWeekly || recurrence == RecMonthly
}

func isoWeekday(d time.Time) int {
	if wd := int(d.Weekday()); wd != 0 {
		return wd
	}
	return 7
}

// FirstDue is the first deadline of a series that starts on start (FR-007): the start day
// itself for a daily task, the N-th day for every N days, the first chosen weekday, or the
// chosen day of the month (its last day when the month is shorter, BR-047), from start on.
func FirstDue(start time.Time, recurrence string, intervalDays, weekday, monthDay int) time.Time {
	switch recurrence {
	case RecEveryN:
		return start.AddDate(0, 0, max(intervalDays, 1)-1)
	case RecWeekly:
		return start.AddDate(0, 0, (weekday-isoWeekday(start)+7)%7)
	case RecMonthly:
		first := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location())
		d := first.AddDate(0, 0, min(monthDay, lastDayOf(first))-1)
		if d.Before(start) {
			next := first.AddDate(0, 1, 0)
			d = next.AddDate(0, 0, min(monthDay, lastDayOf(next))-1)
		}
		return d
	default: // daily
		return start
	}
}

// plan fills in what depends on today: a recurring task starts today unless told
// otherwise, never earlier, and its first deadline follows from the rule when not given.
func (c *checked) plan(today time.Time) error {
	if !IsPeriodic(c.Recurrence) {
		return nil
	}
	if c.start == nil {
		c.start = &today
	}
	if c.start.Before(today) {
		return httpx.Invalid("startDate cannot be in the past")
	}
	if c.due == nil {
		interval, weekday, monthDay := 0, 0, 0
		if c.IntervalDays != nil {
			interval = *c.IntervalDays
		}
		if c.weekday != nil {
			weekday = *c.weekday
		}
		if c.monthDay != nil {
			monthDay = *c.monthDay
		}
		d := FirstDue(*c.start, c.Recurrence, interval, weekday, monthDay)
		c.due = &d
	} else if c.due.Before(*c.start) {
		return httpx.Invalid("dueDate is before startDate")
	}
	if c.end != nil && c.end.Before(*c.due) {
		return httpx.Invalid("endDate is before the first deadline")
	}
	return nil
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
	// An image in the text must be one of the files sent with it.
	attached := map[int64]bool{}
	for _, id := range in.FileIDs {
		attached[id] = true
	}
	for _, id := range InlineImages(c.Text) {
		if !attached[id] {
			return nil, httpx.Invalid("text shows image %d, which is not among fileIds", id)
		}
	}
	if len(in.BasisDocNo) > 100 {
		return nil, httpx.Invalid("basisDocNo is too long")
	}
	if in.Priority != nil {
		switch p := strings.ToUpper(strings.TrimSpace(*in.Priority)); p {
		case "":
			c.Priority = nil
		case PriorityHigh, PriorityMedium, PriorityLow:
			c.Priority = &p
		default:
			return nil, httpx.Invalid("priority must be HIGH, MEDIUM or LOW")
		}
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
	if c.start, err = parseDate("startDate", in.StartDate); err != nil {
		return nil, err
	}
	periodic := IsPeriodic(in.Recurrence)
	switch {
	case in.Recurrence == RecPermanent:
		if c.due != nil {
			return nil, httpx.Invalid("a permanent task has no dueDate")
		}
	case in.Recurrence == RecOnce:
		if c.due == nil {
			return nil, httpx.Invalid("dueDate is required")
		}
	case periodic: // the first deadline may be worked out from the rule
	default:
		return nil, httpx.Invalid("recurrence must be ONCE, DAILY, EVERY_N_DAYS, WEEKLY, MONTHLY or PERMANENT")
	}
	if !periodic && (in.IntervalDays != nil || in.Weekday != nil || in.MonthDay != nil || c.end != nil || c.start != nil) {
		return nil, httpx.Invalid("startDate, intervalDays, weekday, monthDay and endDate apply to recurring tasks only")
	}
	if in.Recurrence != RecEveryN && in.IntervalDays != nil {
		return nil, httpx.Invalid("intervalDays applies to EVERY_N_DAYS only")
	}
	if in.Recurrence != RecWeekly && in.Weekday != nil {
		return nil, httpx.Invalid("weekday applies to WEEKLY only")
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
		var wd int
		switch {
		case in.Weekday != nil:
			wd = *in.Weekday
		case c.due != nil:
			wd = isoWeekday(*c.due)
		default:
			return nil, httpx.Invalid("weekday is required")
		}
		if wd < 1 || wd > 7 {
			return nil, httpx.Invalid("weekday must be from 1 (Monday) to 7 (Sunday)")
		}
		if c.due != nil && isoWeekday(*c.due) != wd {
			return nil, httpx.Invalid("dueDate does not fall on weekday %d", wd)
		}
		c.weekday = &wd
	case RecMonthly:
		var day int
		switch {
		case in.MonthDay != nil:
			day = *in.MonthDay
		case c.due != nil:
			day = c.due.Day()
		default:
			return nil, httpx.Invalid("monthDay is required")
		}
		if day < 1 || day > 31 {
			return nil, httpx.Invalid("monthDay must be from 1 to 31")
		}
		// The first deadline must be its month's "day": the day itself, or the month's
		// last day when the month is shorter (BR-047).
		if c.due != nil && c.due.Day() != min(day, lastDayOf(*c.due)) {
			return nil, httpx.Invalid("dueDate does not fall on monthDay %d", day)
		}
		c.monthDay = &day
	}
	if c.due != nil && c.end != nil && c.end.Before(*c.due) {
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
