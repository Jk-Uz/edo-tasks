package server_test

// The home page's overview table: task–executor pairs by vertical, unit and executor.

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

type cellsT struct {
	Total, Done, InProgress, Today, Near, Overdue int64
	ByDocType, ByForm                             map[string]int64
}

func (c cellsT) short() string {
	return fmt.Sprintf("%d/%d/%d/%d/%d/%d", c.Total, c.Done, c.InProgress, c.Today, c.Near, c.Overdue)
}

type overviewT struct {
	Columns struct {
		DocTypes, Forms []struct {
			ID          int64
			Code, Label string
		}
	}
	Total  cellsT
	Groups []struct {
		UnitID   int64
		Label    string
		HeadName *string
		Cells    cellsT
		Rows     []struct {
			Kind     string
			UnitID   int64
			Label    string
			External bool
			People   []struct {
				ID       int64
				FullName string
				Cells    cellsT
			}
			Cells cellsT
		}
	}
	Executors *struct {
		Items []struct {
			EmployeeID int64
			FullName   string
			UnitName   *string
			External   bool
			Cells      cellsT
		}
		Total int64
	}
}

// people lists everyone shown in the groups' rows.
func (o overviewT) people() string {
	var out []string
	for _, g := range o.Groups {
		for _, r := range g.Rows {
			for _, p := range r.People {
				out = append(out, p.FullName)
			}
		}
	}
	return strings.Join(out, ",")
}

func TestDashboardOverview(t *testing.T) {
	w := newReportWorld(t)
	g := w.giver

	// Karimov is released from the shared task 1; Saidov still works on it.
	x, _ := open(g, w.t1).ex(t, w.karimovID)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/release", w.t1, x), nil, nil)

	var o overviewT
	g.ok("GET", "/dashboard/overview", nil, &o)
	// Pairs: t1 Karimov (released → done) and Saidov, t2 near, t3 today, t4 overdue,
	// t5 Karimov (its co-executor Saidov is not counted), t6 done.
	if got := o.Total.short(); got != "7/3/3/1/1/1" {
		t.Fatalf("total (total/done/inProgress/today/near/overdue): %s", got)
	}
	// By form and doc type: overdue pairs only (t4).
	if o.Total.ByForm[fmt.Sprint(w.form)] != 1 || o.Total.ByDocType[fmt.Sprint(w.doc)] != 1 {
		t.Errorf("by form / doc type: %v %v", o.Total.ByForm, o.Total.ByDocType)
	}
	if len(o.Columns.DocTypes) != 1 || o.Columns.DocTypes[0].ID != w.doc || len(o.Columns.Forms) != 1 || o.Columns.Forms[0].Code != "AX" {
		t.Errorf("columns: %+v", o.Columns)
	}
	if o.Executors != nil {
		t.Errorf("executors in the units view: %+v", o.Executors)
	}
	// The groups add up to the total.
	var sum int64
	for _, grp := range o.Groups {
		var rows int64
		for _, r := range grp.Rows {
			rows += r.Cells.Total
			var people int64
			for _, p := range r.People {
				people += p.Cells.Total
			}
			if people != r.Cells.Total {
				t.Errorf("row %d: people add up to %d, the row says %d", r.UnitID, people, r.Cells.Total)
			}
		}
		if rows != grp.Cells.Total {
			t.Errorf("group %s: rows add up to %d, the group says %d", grp.Label, rows, grp.Cells.Total)
		}
		sum += grp.Cells.Total
	}
	if sum != o.Total.Total {
		t.Fatalf("groups add up to %d, total %d", sum, o.Total.Total)
	}
	// Everyone in the organisation is listed, also with no tasks (zero cells): the deputies
	// in their blocks, and empty units. The Rahbariyat block is an ordinary block too (there
	// is no "Rais" left out): its people are listed with zeros.
	if len(o.Groups) != 3 || o.Groups[0].UnitID != w.structure.rais || o.Groups[1].UnitID != w.depA || o.Groups[2].UnitID != w.depB ||
		o.Groups[1].HeadName == nil || *o.Groups[1].HeadName != "Heada" || o.Groups[0].Cells.Total != 0 {
		t.Fatalf("groups: %+v", o.Groups)
	}
	a, b := o.Groups[1], o.Groups[2]
	if len(a.Rows) != 3 || a.Rows[0].Kind != "direct" || a.Rows[0].Cells.Total != 0 || len(a.Rows[0].People) != 1 || a.Rows[0].People[0].FullName != "Heada" ||
		a.Rows[1].Kind != "unit" || a.Rows[1].Cells.Total != 0 || len(a.Rows[1].People) != 0 ||
		a.Rows[2].UnitID != w.structure.sectionA1 || a.Rows[2].Cells.short() != "4/3/1/0/1/0" ||
		len(a.Rows[2].People) != 1 || a.Rows[2].People[0].FullName != "Karimov" {
		t.Errorf("vertical A: %+v", a.Rows)
	}
	if len(b.Rows) != 3 || b.Rows[0].Kind != "direct" || b.Rows[0].Cells.Total != 0 ||
		b.Rows[1].UnitID != w.deptB || b.Rows[1].External || b.Rows[1].Cells.short() != "2/0/2/1/0/0" ||
		b.Rows[2].UnitID != w.kadUnit || b.Rows[2].External || b.Rows[2].Cells.short() != "1/0/0/0/0/1" {
		t.Errorf("vertical B: %+v", b.Rows)
	}
	if k := a.Rows[2].People[0]; k.Cells.short() != "4/3/1/0/1/0" || k.Cells.ByForm[fmt.Sprint(w.form)] != 0 {
		t.Errorf("Karimov's cells: %+v", k.Cells)
	}
	if h := a.Rows[0].People[0]; h.Cells.Total != 0 || h.Cells.ByForm == nil {
		t.Errorf("Heada's cells (no tasks, zeros): %+v", h.Cells)
	}

	// A filter that picks people adds nobody with zero cells, and counts only that person:
	// Saidov shares task 1 but is not counted, so the table agrees with the cards.
	g.ok("GET", fmt.Sprintf("/dashboard/overview?executorId=%d", w.karimovID), nil, &o)
	if o.people() != "Karimov" || len(o.Groups) != 1 || o.Total.Total != 4 {
		t.Errorf("executor filter: people %s, %d groups", o.people(), len(o.Groups))
	}

	// By executor, paged.
	g.ok("GET", "/dashboard/overview?view=executors&size=2", nil, &o)
	if len(o.Groups) != 0 || o.Executors == nil || o.Executors.Total != 7 || len(o.Executors.Items) != 2 ||
		o.Executors.Items[0].FullName != "Karimov" || o.Executors.Items[0].Cells.short() != "4/3/1/0/1/0" ||
		o.Executors.Items[1].FullName != "Saidov" || o.Executors.Items[1].External {
		t.Fatalf("executors page 1: %+v", o.Executors)
	}
	g.ok("GET", "/dashboard/overview?view=executors&size=2&page=1", nil, &o)
	if len(o.Executors.Items) != 2 || o.Executors.Items[0].FullName != "Qodirov" || o.Executors.Items[0].External || o.Executors.Total != 7 ||
		o.Executors.Items[1].FullName != "Giver" || o.Executors.Items[1].Cells.Total != 0 || o.Executors.Items[1].UnitName == nil {
		t.Fatalf("executors page 2 (people with no tasks follow, by name): %+v", o.Executors)
	}
	g.ok("GET", "/dashboard/overview?view=executors&size=50", nil, &o)
	// The head of Rahbariyat is an ordinary person in the list now (no "Rais" left out).
	listed := false
	for _, it := range o.Executors.Items {
		listed = listed || it.FullName == "Rais"
	}
	if !listed {
		t.Errorf("the head of Rahbariyat is not listed by executor: %+v", o.Executors.Items)
	}
	g.fails("unknown view", "GET", "/dashboard/overview?view=salary", nil, 400, "ERR-VALIDATION")

	// A deactivated block is not a group any more.
	if _, err := w.e.pool.Exec(context.Background(), `update org_unit set active = false where id = $1`, w.structure.rais); err != nil {
		t.Fatal(err)
	}
	g.ok("GET", "/dashboard/overview", nil, &o)
	if len(o.Groups) != 2 || o.Groups[0].UnitID != w.depA || o.Groups[1].UnitID != w.depB {
		t.Errorf("groups after Rahbariyat is deactivated: %+v", o.Groups)
	}

	// A deputy sees only his own vertical's people (BR-057).
	w.headA.ok("GET", "/dashboard/overview", nil, &o)
	if o.people() != "Heada,Karimov" || o.Total.Total != 4 || len(o.Groups) != 1 {
		t.Errorf("head A: people %s, total %d, %d groups", o.people(), o.Total.Total, len(o.Groups))
	}
	w.headB.ok("GET", "/dashboard/overview", nil, &o)
	if o.people() != "Headb,Saidov,Qodirov" || o.Total.Total != 3 {
		t.Errorf("head B: people %s, total %d", o.people(), o.Total.Total)
	}
	w.headB.ok("GET", "/dashboard/overview?view=executors", nil, &o)
	for _, it := range o.Executors.Items {
		if it.FullName == "Karimov" {
			t.Errorf("head B sees Karimov by executor")
		}
	}
}
