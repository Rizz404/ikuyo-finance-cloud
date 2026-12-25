package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/auth"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/config"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/server"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server berhenti", "error", err.Error())
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return fmt.Errorf("konfigurasi: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Koneksi dibuat saat dipakai; database yang belum siap terlihat di /healthz.
	db, err := pgxpool.NewWithConfig(ctx, cfg.Database)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer db.Close()

	ln, err := net.Listen("tcp", cfg.HTTPAddr)
	if err != nil {
		return err
	}
	logger.Info("server berjalan", "address", ln.Addr().String())

	handler := server.New(db, auth.NewVerifier(cfg.Issuer, logger), logger)
	return server.Serve(ctx, ln, handler, logger)
}
