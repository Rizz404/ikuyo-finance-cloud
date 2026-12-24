package server

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/auth"
)

const userIDKey = "user_id"

// Semua route wajib login kecuali yang disebut di sini.
func (h *handler) authenticate(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		if c.Path() == "/healthz" {
			return next(c)
		}

		ctx := c.Request().Context()
		scheme, token, _ := strings.Cut(c.Request().Header.Get(echo.HeaderAuthorization), " ")
		if !strings.EqualFold(scheme, "Bearer") || token == "" {
			return newError(http.StatusUnauthorized, api.Unauthenticated, errors.New("token tidak ada"))
		}
		id, err := h.verifier.Verify(ctx, token)
		if errors.Is(err, auth.ErrKeysUnavailable) {
			// Bukan 401, supaya client tidak menganggap sesinya habis.
			return newError(http.StatusServiceUnavailable, api.Unavailable, err)
		}
		if err != nil {
			return newError(http.StatusUnauthorized, api.Unauthenticated, err)
		}

		if err := h.queries.CreateUser(ctx, id); err != nil {
			return err
		}
		c.Set(userIDKey, id)
		return next(c)
	}
}

func userID(c *echo.Context) uuid.UUID {
	return c.Get(userIDKey).(uuid.UUID)
}

// Log hanya memuat pola route, bukan URL, header, atau isi request. Teks error
// dicatat untuk 401 dan 5xx saja karena error 4xx lain bisa mengutip input.
func logRequests(logger *slog.Logger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			start := time.Now()
			err := next(c)
			if err != nil {
				c.Echo().HTTPErrorHandler(c, err)
			}

			status := http.StatusOK
			if res, unwrapErr := echo.UnwrapResponse(c.Response()); unwrapErr == nil && res.Status != 0 {
				status = res.Status
			}
			attrs := []slog.Attr{
				slog.String("method", c.Request().Method),
				slog.String("route", c.Path()),
				slog.Int("status", status),
				slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			}
			level := slog.LevelInfo
			if status >= 500 && status != http.StatusNotImplemented {
				level = slog.LevelError
			}
			if err != nil && (status == http.StatusUnauthorized || level == slog.LevelError) {
				attrs = append(attrs, slog.String("error", errorText(err)))
			}
			logger.LogAttrs(c.Request().Context(), level, "request", attrs...)
			return nil
		}
	}
}

// Pesan PostgreSQL bisa memuat nilai baris, jadi yang dicatat hanya kodenya.
func errorText(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return fmt.Sprintf("postgres %s (tabel %q, constraint %q)", pgErr.Code, pgErr.TableName, pgErr.ConstraintName)
	}
	return err.Error()
}

func recoverPanic(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) (err error) {
		defer func() {
			r := recover()
			if r == nil {
				return
			}
			if r == http.ErrAbortHandler {
				panic(r)
			}
			err = errors.New(describePanic(r))
		}()
		return next(c)
	}
}

// Nilai panic dan argumen fungsi tidak dicatat karena bisa berisi data pengguna.
func describePanic(r any) string {
	var text strings.Builder
	if runtimeErr, ok := r.(runtime.Error); ok {
		fmt.Fprintf(&text, "panic: %s", runtimeErr.Error())
	} else {
		fmt.Fprintf(&text, "panic bertipe %T", r)
	}
	pcs := make([]uintptr, 16)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		frame, more := frames.Next()
		fmt.Fprintf(&text, "; %s %s:%d", frame.Function, frame.File, frame.Line)
		if !more {
			return text.String()
		}
	}
}
