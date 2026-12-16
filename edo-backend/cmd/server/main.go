// Command server runs the EDO backend: applies pending migrations, then serves HTTP.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/config"
	"edo-backend/internal/convert"
	"edo-backend/internal/crypt"
	"edo-backend/internal/db"
	"edo-backend/internal/file"
	"edo-backend/internal/history"
	"edo-backend/internal/job"
	"edo-backend/internal/migrations"
	"edo-backend/internal/reestr"
	"edo-backend/internal/secret"
	"edo-backend/internal/server"
	"edo-backend/internal/telegram"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(envOr("CONFIG_DIR", "configs"), os.Getenv("APP_PROFILE"))
	if err != nil {
		return err
	}
	setupLogger(cfg.Log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, cfg.Datasource.URL())
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := migrate(ctx, cfg, pool); err != nil {
		return err
	}

	// The task content is encrypted (docs/data-encryption.md). Without the master key, or
	// with one that does not open the data keys, the backend does not start (D26).
	master, err := crypt.ParseMasterKey(os.Getenv(crypt.MasterKeyEnv))
	if err != nil {
		return err
	}
	vault, err := crypt.Load(ctx, pool, master)
	if err != nil {
		return err
	}
	store, err := file.NewStorage(ctx, cfg.Files)
	if err != nil {
		return err
	}
	if err := convert.Run(ctx, pool, vault, store); err != nil {
		return err
	}

	audit := history.NewAudit(pool)
	box, err := secret.New(cfg.Auth.SecretKey)
	if err != nil {
		return err
	}
	if box == nil {
		slog.Info("auth.secret-key is not set: sign-in through outside providers (SSO) is unavailable")
	}
	authSvc, err := auth.NewService(pool, cfg.Auth, audit, box, nil)
	if err != nil {
		return err
	}
	if err := authSvc.BootstrapAdmin(ctx); err != nil {
		return err
	}

	tg := telegram.NewService(pool, box, nil, cfg.Telegram.APIURL, cfg.Auth.PublicURL)
	var scanner file.Scanner
	if cfg.Files.ClamAV != "" {
		scanner = &file.ClamAV{Addr: cfg.Files.ClamAV}
	} else {
		slog.Info("files.clamav is not set: uploaded files are not scanned for viruses")
	}
	files := file.NewService(pool, store, scanner, audit, vault)
	if cfg.Jobs.Enabled {
		every := cfg.Jobs.Every
		if every <= 0 {
			every = time.Minute
		}
		go job.NewRunner(pool, tg.Deliver, files.Maintain).Run(ctx, every)
		go tg.Poll(ctx)
	}

	if cfg.Auth.DevLogin {
		slog.Warn("development sign-in is ON: anyone who opens the site can sign in as any person without a password (auth.dev-login, EDO_DEV_LOGIN)")
	}

	srv := &http.Server{
		Addr: fmt.Sprintf(":%d", cfg.Server.Port),
		Handler: server.New(server.Deps{
			Pool:     pool,
			Auth:     authSvc,
			Session:  cfg.Auth.Session,
			Audit:    audit,
			Box:      box,
			Vault:    vault,
			Telegram: tg,
			Files:    files,
			Version:  cfg.App.Version,
			DevLogin: cfg.Auth.DevLogin,
			CORS:     cfg.CORS,
			Reestr:   reestr.New(cfg.Reestr),
		}),
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
	}

	failed := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", srv.Addr, "version", cfg.App.Version)
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// migrate applies pending migrations, or — when automatic migration is off — refuses to
// start on a schema that is behind the binary.
func migrate(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool) error {
	runner, err := migrations.New(ctx, pool, cfg.Datasource.Schema)
	if err != nil {
		return err
	}
	defer runner.Close()
	if cfg.Migrations.Auto {
		return runner.Up(ctx)
	}
	pending, err := runner.Pending(ctx)
	if err != nil {
		return err
	}
	if pending > 0 {
		return fmt.Errorf("%d schema migration(s) not applied; run the migrator or set migrations.auto", pending)
	}
	return nil
}

func setupLogger(c config.Log) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(c.Level)); err != nil {
		level = slog.LevelInfo
	}
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler = slog.NewJSONHandler(os.Stdout, opts)
	if strings.EqualFold(c.Format, "text") {
		h = slog.NewTextHandler(os.Stdout, opts)
	}
	slog.SetDefault(slog.New(h))
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
