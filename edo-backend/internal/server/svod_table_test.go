package server_test

// The svod by organisation carries the paper report "Topshiriqlar — ijrochilar kesimida":
// blocks, units and people, every column filled, zeros included.

import (
	"fmt"
	"testing"
)

type tableCellsT struct {
	Total      int64
	Done       struct{ Total, OnTime, Late int64 }
	InProgress struct {
		Total      int64
		ByDeadline struct{ WithTime, Near, Overdue int64 }
		ByDocType  map[string]int64
		ByForm     map[string]int64
	}
}

func (c tableCellsT) short() string {
	d, o := c.Done, c.InProgress
	return fmt.Sprintf("%d|%d/%d/%d|%d/%d/%d/%d", c.Total, d.Total, d.OnTime, d.Late,
		o.Total, o.ByDeadline.WithTime, o.ByDeadline.Near, o.ByDeadline.Overdue)
}

type svodTableT struct {
	Table *struct {
		Columns struct{ DocTypes, Forms []struct{ ID int64 } }
		Total   tableCellsT
		Groups  []struct {
			UnitID   int64
			Label    string
			HeadName *string
			Cells    tableCellsT
			Rows     []struct {
				Kind   string
				No     *int
				UnitID int64
				Label  string
				Cells  tableCellsT
				People []struct {
					ID       int64
					FullName string
					Cells    tableCellsT
				}
			}
		}
	}
}

func TestSvodTable(t *testing.T) {
	w := newReportWorld(t)
	g := w.giver
	x, _ := open(g, w.t1).ex(t, w.karimovID)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/release", w.t1, x), nil, nil)

	var s svodTableT
	g.ok("GET", "/reports/svod?groupBy=organization", nil, &s)
	if s.Table == nil {
		t.Fatal("no table with groupBy=organization")
	}
	tb := s.Table
	// 7 pairs (t1 once for each equal executor, t5's co-executor not counted): 3 done (t1 for
	// Karimov, released; t6 late), 4 not done: 1 with time, today + near, 1 overdue.
	if got := tb.Total.short(); got != "7|3/2/1|4/1/2/1" {
		t.Fatalf("total: %s", got)
	}
	doc, form := fmt.Sprint(w.doc), fmt.Sprint(w.form)
	// By doc type and form: overdue pairs only (t4).
	if tb.Total.InProgress.ByDocType[doc] != 1 || tb.Total.InProgress.ByForm[form] != 1 {
		t.Errorf("not done by doc type / form: %+v", tb.Total.InProgress)
	}
	// The Rahbariyat block comes first, with zeros (no "Rais" is left out any more).
	if len(tb.Groups) != 3 || tb.Groups[0].UnitID != w.structure.rais || tb.Groups[0].Cells.Total != 0 ||
		tb.Groups[1].HeadName == nil || *tb.Groups[1].HeadName != "Heada" {
		t.Fatalf("groups: %+v", tb.Groups)
	}
	a := tb.Groups[1]
	if len(a.Rows) != 3 || a.Rows[0].Kind != "direct" || a.Rows[0].No != nil ||
		a.Rows[1].No == nil || *a.Rows[1].No != 1 || a.Rows[2].No == nil || *a.Rows[2].No != 2 {
		t.Fatalf("block A rows: %+v", a.Rows)
	}
	// Karimov: his 4 pairs as in the overview; t6 was done late.
	k := a.Rows[2].People[0]
	if k.FullName != "Karimov" || k.Cells.short() != "4|3/2/1|1/0/1/0" {
		t.Errorf("Karimov: %s %s", k.FullName, k.Cells.short())
	}
	// Nobody's figures are missing: a person with no tasks has zeros in every column.
	h := a.Rows[0].People[0]
	if h.FullName != "Heada" || h.Cells.short() != "0|0/0/0|0/0/0/0" {
		t.Errorf("Heada: %+v", h.Cells)
	}
	if v, ok := h.Cells.InProgress.ByDocType[doc]; !ok || v != 0 {
		t.Errorf("Heada's doc-type column is missing: %+v", h.Cells.InProgress.ByDocType)
	}
	if v, ok := h.Cells.InProgress.ByForm[form]; !ok || v != 0 {
		t.Errorf("Heada's form column is missing: %+v", h.Cells.InProgress.ByForm)
	}
	// Rows and groups add up.
	var sum int64
	for _, grp := range tb.Groups {
		var rows int64
		for _, r := range grp.Rows {
			rows += r.Cells.Total
			var people int64
			for _, p := range r.People {
				people += p.Cells.Total
			}
			if people != r.Cells.Total {
				t.Errorf("row %d: people %d, row %d", r.UnitID, people, r.Cells.Total)
			}
		}
		if rows != grp.Cells.Total {
			t.Errorf("group %s: rows %d, group %d", grp.Label, rows, grp.Cells.Total)
		}
		sum += grp.Cells.Total
	}
	if sum != tb.Total.Total {
		t.Errorf("groups %d, total %d", sum, tb.Total.Total)
	}

	// Other groupings keep the plain rows only.
	var other svodTableT
	g.ok("GET", "/reports/svod?groupBy=executor", nil, &other)
	if other.Table != nil {
		t.Errorf("table with groupBy=executor")
	}
}
