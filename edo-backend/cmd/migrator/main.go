// Command migrator runs schema migrations by hand, for installations that keep
// migrations.auto off:
//
//	migrator up       apply all pending migrations
//	migrator status   list migrations and their state
//	migrator down     roll back the latest migration
package main

import (
	"context"
	"fmt"
	"os"

	"edo-backend/internal/config"
	"edo-backend/internal/db"
	"edo-backend/internal/migrations"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "migrator:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) != 2 {
		return fmt.Errorf("usage: migrator up|status|down")
	}
	dir := os.Getenv("CONFIG_DIR")
	if dir == "" {
		dir = "configs"
	}
	cfg, err := config.Load(dir, os.Getenv("APP_PROFILE"))
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, err := db.Open(ctx, cfg.Datasource.URL())
	if err != nil {
		return err
	}
	defer pool.Close()

	runner, err := migrations.New(ctx, pool, cfg.Datasource.Schema)
	if err != nil {
		return err
	}
	defer runner.Close()

	switch os.Args[1] {
	case "up":
		return runner.Up(ctx)
	case "down":
		return runner.Down(ctx)
	case "status":
		statuses, err := runner.Status(ctx)
		if err != nil {
			return err
		}
		for _, s := range statuses {
			fmt.Printf("%-8s %s\n", s.State, s.Source.Path)
		}
		return nil
	default:
		return fmt.Errorf("unknown command %q (want up, status or down)", os.Args[1])
	}
}
