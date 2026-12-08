package numbering

import (
	"testing"
	"time"
)

var day = time.Date(2026, 3, 7, 0, 0, 0, 0, time.UTC)

func TestRender(t *testing.T) {
	cases := []struct {
		tpl   string
		n     int64
		want  string
		scope string
	}{
		{"{DOC}-{YYYY}-{NNNN}", 142, "RT-2026-0142", "RT-2026-{N}"},
		{"{DOC}-{YYYY}-{NNNN}", 12345, "RT-2026-12345", "RT-2026-{N}"}, // counter grows past its width
		{"{NNN}/{MM}.{YY}", 7, "007/03.26", "{N}/03.26"},
		{"{N}", 5, "5", "{N}"},
		{"T {DOC}_{NN}", 1, "T RT_01", "T RT_{N}"},
	}
	for _, c := range cases {
		tpl, err := Parse(c.tpl)
		if err != nil {
			t.Errorf("Parse(%q): %v", c.tpl, err)
			continue
		}
		if got := tpl.Render("RT", day, c.n); got != c.want {
			t.Errorf("%q: Render = %q, want %q", c.tpl, got, c.want)
		}
		if got := tpl.ScopeKey("RT", day); got != c.scope {
			t.Errorf("%q: ScopeKey = %q, want %q", c.tpl, got, c.scope)
		}
	}
}

func TestCounterScope(t *testing.T) {
	// The default: RT-1, RT-2, … one counter per document type that never restarts.
	def, _ := Parse(Default)
	if got := def.Render("RT", day, 1); got != "RT-1" {
		t.Errorf("default number: %s", got)
	}
	if def.ScopeKey("RT", day) != def.ScopeKey("RT", day.AddDate(3, 0, 0)) {
		t.Error("the default counter restarts in a new year")
	}
	if def.ScopeKey("RT", day) == def.ScopeKey("IF", day) {
		t.Error("document types share one counter")
	}

	tpl, _ := Parse("{DOC}-{YYYY}-{NNNN}")
	nextYear := day.AddDate(1, 0, 0)
	if tpl.ScopeKey("RT", day) == tpl.ScopeKey("RT", nextYear) {
		t.Error("counter does not restart in a new year")
	}
	if tpl.ScopeKey("RT", day) == tpl.ScopeKey("IF", day) {
		t.Error("document types share one counter")
	}
	if tpl.ScopeKey("RT", day) != tpl.ScopeKey("RT", day.AddDate(0, 5, 0)) {
		t.Error("counter restarts within one year although the template has no month")
	}
}

func TestParseRejects(t *testing.T) {
	for _, s := range []string{
		"",
		"{DOC}-{YYYY}",        // no counter
		"{NN}-{NNNN}",         // two counters
		"{DOC}-{YEAR}-{NNNN}", // unknown token
		"{NNNNNNNNNN}",        // counter too wide
		"{DOC}<script>{NNNN}", // characters not allowed
		"{DOC}-{NNNN",         // unclosed brace is a literal with a brace
		"№{NNNN}",             // non-ASCII literal
		"{DOC}-{YYYY}-{NNNN}-" + "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx", // too long
	} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) accepted", s)
		}
	}
}
