package server_test

// A deputy chairman sees only his own vertical in breakdowns and series (BR-057, BR-060).

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

func TestVerticalBreakdowns(t *testing.T) {
	w := newReportWorld(t)

	names := func(a api, path string) string {
		t.Helper()
		var rows []struct {
			FullName string
			Total    int64
		}
		a.ok("GET", path, nil, &rows)
		var out []string
		for _, r := range rows {
			out = append(out, fmt.Sprintf("%s:%d", r.FullName, r.Total))
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	// Task 1 is shared by Karimov (vertical A) and Saidov (vertical B); each deputy sees it,
	// but only under his own people.
	if got := names(w.headA, "/dashboard/by-executor"); got != "Karimov:4" {
		t.Errorf("head A by executor: %s", got)
	}
	if got := names(w.headB, "/dashboard/by-executor"); got != "Qodirov:1,Saidov:2" {
		t.Errorf("head B by executor: %s", got)
	}
	// The unscoped giver sees everyone; a head over the Rahbariyat block (no "Rais" who sees
	// all) sees nobody there.
	if got := names(w.giver, "/dashboard/by-executor"); got != "Karimov:4,Qodirov:1,Saidov:2" {
		t.Errorf("giver by executor: %s", got)
	}
	if got := names(w.rais, "/dashboard/by-executor"); got != "" {
		t.Errorf("head of Rahbariyat by executor: %s", got)
	}
	// An executor sees only himself.
	if got := names(w.saidov, "/dashboard/by-executor"); got != "Saidov:2" {
		t.Errorf("Saidov by executor: %s", got)
	}

	units := func(a api, parent int64) string {
		t.Helper()
		var lvl struct {
			Units []struct {
				Label string
				Total int64
			}
		}
		a.ok("GET", fmt.Sprintf("/dashboard/by-unit?parentId=%d", parent), nil, &lvl)
		var out []string
		for _, u := range lvl.Units {
			out = append(out, fmt.Sprintf("%s:%d", u.Label, u.Total))
		}
		return strings.Join(out, ",")
	}
	if got := units(w.headA, 0); got != "Rais o'rinbosari A:4" {
		t.Errorf("head A, blocks: %s", got)
	}
	if got := units(w.headB, 0); got != "Rais o'rinbosari B:3" {
		t.Errorf("head B, blocks: %s", got)
	}
	if got := units(w.giver, 0); got != "Rais o'rinbosari A:4,Rais o'rinbosari B:3" {
		t.Errorf("giver, blocks: %s", got)
	}

	var sv struct {
		Rows []struct {
			Keys  []string
			Total int64
		}
		Total struct{ Total int64 }
	}
	w.headA.ok("GET", "/reports/svod?groupBy=executor", nil, &sv)
	var keys []string
	for _, r := range sv.Rows {
		keys = append(keys, fmt.Sprintf("%s:%d", r.Keys[0], r.Total))
	}
	if got := strings.Join(keys, ","); got != "Karimov:4" || sv.Total.Total != 4 {
		t.Errorf("head A svod by executor: %s, total %d", got, sv.Total.Total)
	}
	w.headB.ok("GET", "/reports/svod?groupBy=unit,status", nil, &sv)
	for _, r := range sv.Rows {
		if strings.Contains(r.Keys[0], "A1") {
			t.Errorf("head B svod shows vertical A's unit: %+v", r)
		}
	}
}

func TestSeriesVisibility(t *testing.T) {
	w := newWorld(t)
	weekly := func(executor int64) map[string]any {
		return with(w.base(executor), "recurrence", "WEEKLY")
	}
	toA := w.send(weekly(w.karimovID)) // vertical A
	toB := w.send(weekly(w.saidovID))  // vertical B
	if toA.SeriesID == nil || toB.SeriesID == nil {
		t.Fatalf("no series: %+v %+v", toA, toB)
	}
	_, giverB := w.person("giverb", w.depB, map[string]any{"role": "GIVER", "scopeUnitId": w.depB})

	ids := func(a api) string {
		t.Helper()
		var list []struct{ ID int64 }
		a.ok("GET", "/series", nil, &list)
		var out []string
		for _, s := range list {
			out = append(out, fmt.Sprint(s.ID))
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	both := []string{fmt.Sprint(*toA.SeriesID), fmt.Sprint(*toB.SeriesID)}
	sort.Strings(both)
	if got := ids(w.giver); got != strings.Join(both, ",") {
		t.Errorf("unscoped giver: %s", got)
	}
	if got := ids(giverB); got != fmt.Sprint(*toB.SeriesID) {
		t.Errorf("giver of vertical B: %s", got)
	}
	a := fmt.Sprintf("/series/%d", *toA.SeriesID)
	giverB.fails("read another vertical's series", "GET", a, nil, 404, "ERR-NOT-FOUND")
	giverB.fails("end another vertical's series", "PATCH", a, map[string]any{"endDate": day(30)}, 404, "ERR-NOT-FOUND")
	giverB.fails("stop another vertical's series", "POST", a+"/stop", map[string]any{"reason": "kerak emas"}, 404, "ERR-NOT-FOUND")
	giverB.ok("PATCH", fmt.Sprintf("/series/%d", *toB.SeriesID), map[string]any{"endDate": day(30)}, nil)
}
