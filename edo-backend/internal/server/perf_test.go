package server_test

// Load check for FR-054: searching and filtering 10 000 tasks answers in under 3 seconds.
// It takes a while to seed, so it runs only when asked:
//
//	EDO_PERF=1 EDO_TEST_DATABASE_URL=... go test ./internal/server -run TestListPerformance -v

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/crypt"
)

const perfTasks = 10000

func TestListPerformance(t *testing.T) {
	if os.Getenv("EDO_PERF") == "" {
		t.Skip("set EDO_PERF=1 to run the 10 000-task load check")
	}
	w := newWorld(t)
	ctx := context.Background()
	seed := w.send(w.base(w.karimovID))

	// Copies of the seed task: due dates from 60 days ago to 60 days ahead, a third of them
	// done, executors spread over three units (one in a subordinate organisation).
	start := time.Now()
	if _, err := w.e.pool.Exec(ctx, `
		insert into task (number, doc_type_id, task_type_id, form_id, giver_id, distribution, recurrence,
		                  due_date, sent_at, completed_at, completed_late)
		select 'PERF-' || g, s.doc_type_id, s.task_type_id, s.form_id,
		       s.giver_id, 'EQUAL', 'ONCE',
		       current_date - 60 + (g % 121), now() - (g % 90) * interval '1 day',
		       case when g % 3 = 0 then now() end, g % 6 = 0
		  from task s, generate_series(1, $2::int) g
		 where s.id = $1`, seed.ID, perfTasks); err != nil {
		t.Fatal(err)
	}
	// The texts are sealed, with their search words, as the backend writes them.
	rows, err := w.e.pool.Query(ctx, `select id, substr(number, 6)::int from task where number like 'PERF-%'`)
	if err != nil {
		t.Fatal(err)
	}
	batch := &pgx.Batch{}
	for rows.Next() {
		var id int64
		var g int
		if err := rows.Scan(&id, &g); err != nil {
			t.Fatal(err)
		}
		text := fmt.Sprintf("Yuklama sinovi topshirig'i %d", g)
		if g%97 == 0 {
			text += " maxsus kalit"
		}
		batch.Queue(`update task set text = $2, search_words = $3 where id = $1`, id, w.e.vault.Seal(crypt.TaskText, text), w.e.vault.Words(text))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := w.e.pool.SendBatch(ctx, batch).Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.pool.Exec(ctx, `
		insert into task_executor (task_id, employee_id, role, status)
		select t.id, x.emp, 'EQUAL', case when t.completed_at is null then 'IN_PROGRESS' else 'RESULT_SUBMITTED' end
		  from task t
		  cross join lateral (values ($1::bigint), (case when t.id % 2 = 0 then $2::bigint else $3::bigint end)) x(emp)
		 where t.number like 'PERF-%'`, w.karimovID, w.saidovID, w.qodirovID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.pool.Exec(ctx, `analyze`); err != nil {
		t.Fatal(err)
	}
	t.Logf("seeded %d tasks in %s", perfTasks, time.Since(start).Round(time.Millisecond))

	const limit = 3 * time.Second
	check := func(who string, a api, path string) {
		t.Helper()
		begin := time.Now()
		resp, err := a.c.Get(a.base + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		took := time.Since(begin)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s %s: status %d", who, path, resp.StatusCode)
		}
		if took > limit {
			t.Errorf("%s %s: %s, over %s", who, path, took, limit)
		}
		t.Logf("%-8s %-60s %6d ms", who, path, took.Milliseconds())
	}
	for _, p := range []struct {
		who string
		a   api
	}{{"giver", w.giver}, {"rais", w.rais}, {"headB", w.headB}, {"karimov", w.karimov}} {
		for _, path := range []string{
			"/tasks?size=20",
			"/tasks?size=20&page=200",
			"/tasks?size=20&q=maxsus",
			"/tasks?size=20&q=PERF-77",
			"/tasks?size=20&status=OVERDUE&sort=-sentAt",
			"/tasks?size=20&deadlineGroup=NEAR",
			fmt.Sprintf("/tasks?size=20&executorId=%d", w.saidovID),
			fmt.Sprintf("/tasks?size=20&unitId=%d&responsible=true", w.depB),
			fmt.Sprintf("/tasks?size=20&docType=%d&from=%s&to=%s", w.doc, day(-30), day(30)),
			"/dashboard/summary",
		} {
			check(p.who, p.a, path)
		}
	}
	check("giver", w.giver, "/dashboard/by-unit")
	check("giver", w.giver, "/reports/svod?groupBy=unit,status")
	check("giver", w.giver, "/reports/tasks.xlsx?status=OVERDUE")
}
