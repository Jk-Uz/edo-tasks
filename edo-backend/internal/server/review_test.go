package server_test

// FR-023: results waiting for the giver stand out in the list and can be filtered.

import (
	"fmt"
	"testing"
)

func TestAwaitingReview(t *testing.T) {
	w := newReportWorld(t) // in task 1 both Karimov and Saidov have sent results
	type item struct {
		ID             int64
		AwaitingReview int
	}
	var list []item
	w.giver.ok("GET", "/tasks?awaitingReview=true&size=50", nil, &list)
	if len(list) != 1 || list[0].ID != w.t1 || list[0].AwaitingReview != 2 {
		t.Fatalf("awaiting review: %+v", list)
	}
	// Once one result is released, one is still waiting.
	c := open(w.giver, w.t1)
	k, _ := c.ex(t, w.karimovID)
	w.giver.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/release", w.t1, k), nil, nil)
	w.giver.ok("GET", "/tasks?awaitingReview=true", nil, &list)
	if len(list) != 1 || list[0].AwaitingReview != 1 {
		t.Fatalf("after one release: %+v", list)
	}
	// An executor is not the one reviewing: no counts for them.
	w.saidov.ok("GET", "/tasks?size=50", nil, &list)
	for _, it := range list {
		if it.AwaitingReview != 0 {
			t.Errorf("executor sees a review count: %+v", it)
		}
	}
	if total := listTotal(w.giver, "awaitingReview=true"); total != 1 {
		t.Errorf("total: %d", total)
	}
}
