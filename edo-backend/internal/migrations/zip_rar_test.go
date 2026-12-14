package migrations_test

import (
	"context"
	"testing"

	"edo-backend/internal/migrations"
)

// Migration 21 adds zip and rar to the allowed file types, keeping what the administrator set.
func TestZipRarAllowed(t *testing.T) {
	pool, schema := open(t)
	ctx := context.Background()
	r, err := migrations.New(ctx, pool, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.UpTo(ctx, 19); err != nil {
		t.Fatal(err)
	}
	// The administrator's own list, zip already in it.
	if _, err := pool.Exec(ctx, `update system_setting set value = '["pdf","txt","zip"]' where key = 'file.allowed_types'`); err != nil {
		t.Fatal(err)
	}
	if err := r.Up(ctx); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := pool.QueryRow(ctx, `select value::text from system_setting where key = 'file.allowed_types'`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != `["pdf", "txt", "zip", "rar"]` {
		t.Errorf("allowed types after migration 21: %s", got)
	}
}
