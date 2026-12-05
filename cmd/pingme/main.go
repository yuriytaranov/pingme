package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"pingme/internal/app"
	"pingme/internal/config"
	"pingme/internal/storage/sqlite"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	subcmd := "serve"
	if len(os.Args) > 1 {
		subcmd = strings.ToLower(strings.TrimSpace(os.Args[1]))
	}

	switch subcmd {
	case "serve":
		runServe(cfg, logger)
	case "backup":
		dest := ""
		if len(os.Args) > 2 {
			dest = os.Args[2]
		}
		runBackup(cfg, dest, logger)
	case "healthcheck":
		runHealthcheck(cfg)
	default:
		fmt.Fprintf(os.Stderr, "Usage: %s [serve | backup [dest_path] | healthcheck]\n", os.Args[0])
		os.Exit(2)
	}
}

func runServe(cfg config.Config, logger *slog.Logger) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	application, err := app.New(ctx, cfg, logger)
	if err != nil {
		logger.Error("failed to initialize app", "err", err)
		os.Exit(1)
	}

	if err := application.Run(ctx); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}

func runBackup(cfg config.Config, dest string, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if dest == "" {
		dir := cfg.BackupDir
		if dir == "" {
			dir = filepath.Join(filepath.Dir(cfg.DatabasePath), "backups")
		}
		dest = filepath.Join(dir, fmt.Sprintf("pingme-%s.db", time.Now().UTC().Format("20060102-150405")))
	}

	store, err := sqlite.Open(ctx, cfg.DatabasePath)
	if err != nil {
		logger.Error("open db for backup failed", "err", err)
		os.Exit(1)
	}
	defer store.Close()

	if err := store.Backup(ctx, dest); err != nil {
		logger.Error("backup failed", "dest", dest, "err", err)
		os.Exit(1)
	}
	logger.Info("backup created successfully via VACUUM INTO", "dest", dest)
}

func runHealthcheck(cfg config.Config) {
	addr := cfg.HTTPAddr
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		os.Exit(1)
	}
	_ = resp.Body.Close()
}
