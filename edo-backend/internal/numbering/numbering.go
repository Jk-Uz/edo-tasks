// Package numbering issues task numbers from a template the administrator sets.
//
// Tokens:
//
//	{DOC}   document type code (RT, IF, ...)
//	{YYYY}  four-digit year        {YY}  two-digit year        {MM}  month
//	{NNNN}  counter, zero-padded to as many digits as there are N (1–9)
//
// The counter restarts whenever the rest of the number changes: with {YYYY} it restarts
// each year, with {MM} each month, with {DOC} it is separate per document type.
// Default: {DOC}-{YYYY}-{NNNN}  →  RT-2026-0142 (BR-007).
package numbering

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const Default = "{DOC}-{YYYY}-{NNNN}"

// Template is a parsed number template.
type Template struct {
	parts []part
}

type part struct {
	token string // "", "DOC", "YYYY", "YY", "MM", "N"
	text  string // literal text when token is ""
	width int    // counter width
}

var (
	tokenRe   = regexp.MustCompile(`\{([^{}]*)\}`)
	literalRe = regexp.MustCompile(`^[A-Za-z0-9 _./-]*$`)
	counterRe = regexp.MustCompile(`^N{1,9}$`)
)

// Parse checks a template and prepares it for use.
func Parse(s string) (*Template, error) {
	if s == "" || len(s) > 60 {
		return nil, errors.New("template must be 1–60 characters")
	}
	t := &Template{}
	counters, pos := 0, 0
	addLiteral := func(text string) error {
		if text == "" {
			return nil
		}
		if !literalRe.MatchString(text) {
			return fmt.Errorf("%q: only letters, digits, space and - _ . / are allowed outside tokens", text)
		}
		t.parts = append(t.parts, part{text: text})
		return nil
	}
	for _, m := range tokenRe.FindAllStringSubmatchIndex(s, -1) {
		if err := addLiteral(s[pos:m[0]]); err != nil {
			return nil, err
		}
		name := s[m[2]:m[3]]
		switch {
		case name == "DOC" || name == "YYYY" || name == "YY" || name == "MM":
			t.parts = append(t.parts, part{token: name})
		case counterRe.MatchString(name):
			counters++
			t.parts = append(t.parts, part{token: "N", width: len(name)})
		default:
			return nil, fmt.Errorf("unknown token {%s}; use {DOC}, {YYYY}, {YY}, {MM} or {NNNN}", name)
		}
		pos = m[1]
	}
	if err := addLiteral(s[pos:]); err != nil {
		return nil, err
	}
	if counters != 1 {
		return nil, errors.New("template must contain exactly one counter, e.g. {NNNN}")
	}
	return t, nil
}

func (t *Template) render(doc string, date time.Time, counter string) string {
	var b strings.Builder
	for _, p := range t.parts {
		switch p.token {
		case "":
			b.WriteString(p.text)
		case "DOC":
			b.WriteString(doc)
		case "YYYY":
			fmt.Fprintf(&b, "%04d", date.Year())
		case "YY":
			fmt.Fprintf(&b, "%02d", date.Year()%100)
		case "MM":
			fmt.Fprintf(&b, "%02d", int(date.Month()))
		case "N":
			if counter == "" {
				b.WriteString("{N}")
			} else {
				b.WriteString(strings.Repeat("0", max(0, p.width-len(counter))) + counter)
			}
		}
	}
	return b.String()
}

// Render builds the number for counter value n.
func (t *Template) Render(doc string, date time.Time, n int64) string {
	return t.render(doc, date, fmt.Sprint(n))
}

// ScopeKey identifies the counter: the number with the counter left as a placeholder.
func (t *Template) ScopeKey(doc string, date time.Time) string {
	return t.render(doc, date, "")
}

// querier is satisfied by the pool and by a transaction.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Issue takes the next number for doc on date. Call it inside the transaction that
// creates the task: the counter row stays locked until commit, so two tasks sent at the
// same moment cannot get the same number, and a rolled-back send leaves no gap.
// A number someone already entered by hand is skipped.
func (t *Template) Issue(ctx context.Context, tx pgx.Tx, doc string, date time.Time) (string, error) {
	scope := t.ScopeKey(doc, date)
	for range 1000 {
		var n int64
		err := tx.QueryRow(ctx,
			`insert into task_number_counter (scope_key, last_no) values ($1, 1)
			 on conflict (scope_key) do update set last_no = task_number_counter.last_no + 1
			 returning last_no`, scope).Scan(&n)
		if err != nil {
			return "", err
		}
		number := t.Render(doc, date, n)
		var taken bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from task where number = $1)`, number).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return number, nil
		}
	}
	return "", errors.New("numbering: no free number found")
}

// Preview shows the number Issue would most likely give next, without taking it.
func (t *Template) Preview(ctx context.Context, q querier, doc string, date time.Time) (string, error) {
	var last int64
	err := q.QueryRow(ctx, `select last_no from task_number_counter where scope_key = $1`, t.ScopeKey(doc, date)).Scan(&last)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	return t.Render(doc, date, last+1), nil
}

// ForDocType returns the template in force for a document type: its own override, or
// the installation's template, or the default.
func ForDocType(ctx context.Context, q querier, docTypeID int64) (tpl *Template, code string, err error) {
	var own, global *string
	err = q.QueryRow(ctx,
		`select r.code, r.number_template,
		        (select value #>> '{}' from system_setting where key = 'task.number_template')
		   from reference_item r where r.id = $1 and r.kind = 'DOC_TYPE'`, docTypeID).Scan(&code, &own, &global)
	if err != nil {
		return nil, "", err
	}
	raw := Default
	if own != nil && *own != "" {
		raw = *own
	} else if global != nil && *global != "" {
		raw = *global
	}
	tpl, err = Parse(raw)
	return tpl, code, err
}
