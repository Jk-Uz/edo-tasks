// Package db holds the connection pool and the transaction helper.
package db

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Open creates the pool and checks the connection. Every connection it hands out first
// tells the database who is acting (see Actor), so the data_change log knows it.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	cfg.PrepareConn = PrepareConn
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db ping: %w", err)
	}
	return pool, nil
}

// InTx runs fn in a transaction: commit when fn returns nil, rollback otherwise.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) // no-op after Commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Sources of a change in the data_change log.
const (
	SourceApp    = "APP"    // a request through the site or the API
	SourceSystem = "SYSTEM" // the application on its own: jobs, the Telegram bot, migrations
)

// Actor is who causes the database changes made with a context: the data_change log
// records it with every changed row.
type Actor struct {
	Source     string // SourceApp or SourceSystem; empty means SourceSystem
	EmployeeID int64  // 0: nobody signed in
	IP         string
	Request    string // "POST /api/tasks/15", "job reminders", "migration"
}

type actorKey struct{}

// WithActor stores a in ctx.
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, a)
}

// ActorFrom returns the actor stored in ctx, or the system.
func ActorFrom(ctx context.Context) Actor {
	a, _ := ctx.Value(actorKey{}).(Actor)
	if a.Source == "" {
		a.Source = SourceSystem
	}
	return a
}

const actorData = "edo.actor" // key in the connection's CustomData: the actor last sent

// PrepareConn sends the context's actor to the connection as session settings (edo.*),
// which the data_change trigger reads. It sends only when the actor differs from the one
// the connection already carries, so a connection reused by the same caller costs nothing.
// Pools not made by Open (tests) can set it as their PrepareConn.
func PrepareConn(ctx context.Context, conn *pgx.Conn) (bool, error) {
	want := ActorFrom(ctx)
	data := conn.PgConn().CustomData()
	if have, ok := data[actorData].(Actor); ok && have == want {
		return true, nil
	}
	actor := ""
	if want.EmployeeID != 0 {
		actor = strconv.FormatInt(want.EmployeeID, 10)
	}
	_, err := conn.Exec(ctx, `select set_config('edo.source', $1, false), set_config('edo.actor_id', $2, false),
		set_config('edo.ip', $3, false), set_config('edo.request', $4, false)`,
		want.Source, actor, want.IP, want.Request)
	if err != nil {
		delete(data, actorData)
		// Without the actor a change would be logged as made by nobody: fail the query and
		// drop the connection rather than write unattributed.
		return false, fmt.Errorf("db: set actor: %w", err)
	}
	data[actorData] = want
	return true, nil
}
