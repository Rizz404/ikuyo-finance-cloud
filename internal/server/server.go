// Package server merangkai Echo, middleware, dan handler HTTP.
package server

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/labstack/echo/v5"
	"github.com/labstack/echo/v5/middleware"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/auth"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/syncer"
)

const (
	maxBodyBytes    = 1 << 20
	requestTimeout  = 10 * time.Second
	shutdownTimeout = 15 * time.Second
)

type handler struct {
	db               *pgxpool.Pool
	queries          *database.Queries
	verifier         *auth.Verifier
	sync             *syncer.Service
	transactionLimit int
}

var _ api.ServerInterface = (*handler)(nil)

func New(db *pgxpool.Pool, verifier *auth.Verifier, logger *slog.Logger) http.Handler {
	return newWithLimit(db, verifier, logger, syncer.TransactionLimit)
}

// newWithLimit memungkinkan test memakai kuota kecil.
func newWithLimit(db *pgxpool.Pool, verifier *auth.Verifier, logger *slog.Logger, transactionLimit int) http.Handler {
	h := &handler{
		db:               db,
		queries:          database.New(db),
		verifier:         verifier,
		sync:             syncer.New(db, transactionLimit),
		transactionLimit: transactionLimit,
	}

	e := echo.New()
	e.Logger = logger
	e.HTTPErrorHandler = handleError
	e.Use(
		logRequests(logger),
		recoverPanic,
		middleware.ContextTimeout(requestTimeout),
		middleware.BodyLimit(maxBodyBytes),
		h.authenticate,
	)
	api.RegisterHandlers(e, h)
	return e
}

// Serve melayani request sampai ctx dibatalkan, lalu menunggu request yang
// masih berjalan.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, logger *slog.Logger) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}

	logger.Info("server dimatikan")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
