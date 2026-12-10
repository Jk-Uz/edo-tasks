package dashboard

import (
	"context"
	"strconv"

	"edo-backend/internal/auth"
	"edo-backend/internal/task"
)

// The svod table ("Topshiriqlar — ijrochilar kesimida") is the overview's units view with
// the columns of the paper report: done on time and late, the tasks not done yet by
// deadline, and the overdue ones by doc type and form. Every figure is present, zero when
// there is nothing, and every doc-type and form column has a value in every row.

type TableDone struct {
	Total  int64 `json:"total"`
	OnTime int64 `json:"onTime"`
	Late   int64 `json:"late"`
}

// TableDeadline splits the tasks not done yet: more than 3 days left (or no due date),
// 0–3 days left, past the due date. The three add up to TableOpen.Total.
type TableDeadline struct {
	WithTime int64 `json:"withTime"`
	Near     int64 `json:"near"`
	Overdue  int64 `json:"overdue"`
}

type TableOpen struct {
	Total      int64            `json:"total"`
	ByDeadline TableDeadline    `json:"byDeadline"`
	ByDocType  map[string]int64 `json:"byDocType"` // column id -> overdue count (not all of Total)
	ByForm     map[string]int64 `json:"byForm"`
}

type TableCells struct {
	Total      int64     `json:"total"`
	Done       TableDone `json:"done"`
	InProgress TableOpen `json:"inProgress"`
}

type TablePerson struct {
	ID       int64      `json:"id"`
	FullName string     `json:"fullName"`
	Cells    TableCells `json:"cells"`
}

// TableRow is "direct" (the block's own people, shown under its heading) or "unit" (a
// bo'lim or a curated organisation, numbered in the block from 1).
type TableRow struct {
	Kind     string        `json:"kind"`
	No       *int          `json:"no"`
	UnitID   int64         `json:"unitId"`
	Label    string        `json:"label"`
	External bool          `json:"external"`
	Cells    TableCells    `json:"cells"`
	People   []TablePerson `json:"people"`
}

type TableGroup struct {
	UnitID   int64      `json:"unitId"`
	Label    string     `json:"label"`
	HeadName *string    `json:"headName"`
	Cells    TableCells `json:"cells"`
	Rows     []TableRow `json:"rows"`
}

type Table struct {
	Columns OverviewColumns `json:"columns"`
	Total   TableCells      `json:"total"`
	Groups  []TableGroup    `json:"groups"`
}

// Table builds the svod table for the reader and filter, like the overview's units view:
// everyone the reader may see is listed, also with no tasks.
func (s *Service) Table(ctx context.Context, p *auth.Principal, f task.Filter, lang string) (*Table, error) {
	cols, err := s.overviewColumns(ctx, lang)
	if err != nil {
		return nil, err
	}
	aggs, members, err := s.overviewData(ctx, p, f)
	if err != nil {
		return nil, err
	}
	total := newCells()
	for _, a := range aggs {
		total.add(a)
	}
	groups, err := s.overviewGroups(ctx, lang, p, f, aggs, members)
	if err != nil {
		return nil, err
	}
	conv := func(c Cells) TableCells { return tableCells(c, cols) }
	out := &Table{Columns: cols, Total: conv(total), Groups: []TableGroup{}}
	for _, g := range groups {
		tg := TableGroup{UnitID: g.UnitID, Label: g.Label, HeadName: g.HeadName, Cells: conv(g.Cells), Rows: []TableRow{}}
		no := 0
		for _, r := range g.Rows {
			tr := TableRow{Kind: r.Kind, UnitID: r.UnitID, Label: r.Label, External: r.External, Cells: conv(r.Cells), People: []TablePerson{}}
			if r.Kind != "direct" {
				no++
				n := no
				tr.No = &n
			}
			for _, pr := range r.People {
				tr.People = append(tr.People, TablePerson{ID: pr.ID, FullName: pr.FullName, Cells: conv(pr.Cells)})
			}
			tg.Rows = append(tg.Rows, tr)
		}
		out.Groups = append(out.Groups, tg)
	}
	return out, nil
}

func tableCells(c Cells, cols OverviewColumns) TableCells {
	open := c.InProgress + c.Overdue
	t := TableCells{
		Total: c.Total,
		Done:  TableDone{Total: c.Done, OnTime: c.Done - c.doneLate, Late: c.doneLate},
		InProgress: TableOpen{
			Total:      open,
			ByDeadline: TableDeadline{WithTime: c.InProgress - c.soon, Near: c.soon, Overdue: c.Overdue},
			ByDocType:  map[string]int64{},
			ByForm:     map[string]int64{},
		},
	}
	for _, d := range cols.DocTypes {
		k := strconv.FormatInt(d.ID, 10)
		t.InProgress.ByDocType[k] = c.ByDocType[k]
	}
	for _, f := range cols.Forms {
		k := strconv.FormatInt(f.ID, 10)
		t.InProgress.ByForm[k] = c.ByForm[k]
	}
	return t
}
