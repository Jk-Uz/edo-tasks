package server_test

// Images pasted into a task's text: kept as [[img:<file id>]] markers that must point at the
// task's own files, shown as 🖼 where images cannot be shown, and carried to every instance
// of a recurring task with its copy of the file.

import (
	"fmt"
	"strings"
	"testing"
)

func TestInlineImages(t *testing.T) {
	w := newWorld(t)
	g := w.giver
	img := mustUpload(g, "Rasm.png", "\x89PNG fake image bytes")
	other := mustUpload(g, "Boshqa.png", "\x89PNG another image")

	// A marker must point at a file sent with the task.
	g.fails("image that is not attached", "POST", "/tasks",
		with(w.base(w.karimovID), "text", fmt.Sprintf("Ko'ring: [[img:%d]]", other), "fileIds", []int64{img}), 400, "ERR-VALIDATION")

	text := fmt.Sprintf("Jadvalni ko'ring:\n[[img:%d]]\nva tahlil qiling.", img)
	sent := w.send(with(w.base(w.karimovID), "text", text, "fileIds", []int64{img}, "recurrence", "WEEKLY"))

	// The card keeps the marker; the file is one of the task's own.
	var card struct {
		Text  string
		Files []struct{ ID int64 }
	}
	g.ok("GET", fmt.Sprintf("/tasks/%d", sent.ID), nil, &card)
	if card.Text != text || len(card.Files) != 1 || card.Files[0].ID != img {
		t.Fatalf("card: %q %+v", card.Text, card.Files)
	}
	// The executor can open it.
	if status, _ := fetch(w.karimov, img); status != 200 {
		t.Errorf("executor opens the pasted image: %d", status)
	}

	// Lists, the series page and Excel show the picture sign instead of the marker.
	var list []struct {
		ID      int64
		Summary string
	}
	g.ok("GET", "/tasks?size=50", nil, &list)
	for _, it := range list {
		if it.ID == sent.ID && it.Summary != "Jadvalni ko'ring:\n🖼\nva tahlil qiling." {
			t.Errorf("list summary: %q", it.Summary)
		}
	}
	var series []struct{ Summary string }
	g.ok("GET", "/series", nil, &series)
	if len(series) != 1 || strings.Contains(series[0].Summary, "[[img:") || !strings.Contains(series[0].Summary, "🖼") {
		t.Errorf("series summary: %+v", series)
	}
	b, resp := download(g, "/reports/tasks.xlsx", "uz")
	if resp.StatusCode != 200 {
		t.Fatalf("export: %d", resp.StatusCode)
	}
	rows := sheetRows(t, b)
	if len(rows) < 2 || strings.Contains(rows[1][4], "[[img:") || !strings.Contains(rows[1][4], "🖼") {
		t.Errorf("Excel text: %q", rows[1][4])
	}

	// The next instance shows the same picture, from its own copy of the file.
	w.finish(sent.ID, w.karimov, w.karimovID)
	in := w.instances(*sent.SeriesID)
	if len(in) != 2 {
		t.Fatalf("instances: %+v", in)
	}
	g.ok("GET", fmt.Sprintf("/tasks/%d", in[1].ID), nil, &card)
	if len(card.Files) != 1 || card.Files[0].ID == img {
		t.Fatalf("next instance files: %+v", card.Files)
	}
	want := strings.Replace(text, fmt.Sprintf("[[img:%d]]", img), fmt.Sprintf("[[img:%d]]", card.Files[0].ID), 1)
	if card.Text != want {
		t.Errorf("next instance text: %q, want %q", card.Text, want)
	}
	if status, body := fetch(w.karimov, card.Files[0].ID); status != 200 || !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("next instance image: %d", status)
	}
}
