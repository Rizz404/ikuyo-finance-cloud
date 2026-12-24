package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/labstack/echo/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
)

type apiError struct {
	status int
	code   api.ProblemCode
	cause  error
}

func newError(status int, code api.ProblemCode, cause error) error {
	return &apiError{status: status, code: code, cause: cause}
}

func (e *apiError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return string(e.code)
}

func (e *apiError) Unwrap() error { return e.cause }

var titles = map[int]string{
	http.StatusBadRequest:            "Request tidak valid",
	http.StatusUnauthorized:          "Perlu login",
	http.StatusForbidden:             "Akun menunggu dihapus",
	http.StatusNotFound:              "Tidak ditemukan",
	http.StatusMethodNotAllowed:      "Method tidak diizinkan",
	http.StatusConflict:              "Perlu sync ulang",
	http.StatusRequestEntityTooLarge: "Request terlalu besar",
	http.StatusInternalServerError:   "Kesalahan server",
	http.StatusNotImplemented:        "Belum tersedia",
	http.StatusServiceUnavailable:    "Layanan tidak tersedia",
}

func classify(err error) (int, api.ProblemCode) {
	var own *apiError
	if errors.As(err, &own) {
		return own.status, own.code
	}
	var connectErr *pgconn.ConnectError
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &connectErr) {
		return http.StatusServiceUnavailable, api.Unavailable
	}

	status := http.StatusInternalServerError
	var coder echo.HTTPStatusCoder
	if errors.As(err, &coder) && coder.StatusCode() != 0 {
		status = coder.StatusCode()
	}
	switch {
	case status == http.StatusNotFound:
		return status, api.NotFound
	case status == http.StatusRequestEntityTooLarge:
		return status, api.PayloadTooLarge
	case status == http.StatusServiceUnavailable:
		return status, api.Unavailable
	case status >= 400 && status < 500:
		return status, api.InvalidRequest
	default:
		return http.StatusInternalServerError, api.InternalError
	}
}

func handleError(c *echo.Context, err error) {
	if res, unwrapErr := echo.UnwrapResponse(c.Response()); unwrapErr == nil && res.Committed {
		return
	}
	status, code := classify(err)
	title := titles[status]
	if title == "" {
		title = http.StatusText(status)
	}
	body, marshalErr := json.Marshal(api.Problem{
		Type:   "about:blank",
		Title:  title,
		Status: status,
		Code:   code,
	})
	if marshalErr != nil {
		c.Logger().Error("problem tidak bisa diserialisasi", "error", marshalErr)
		return
	}
	if status == http.StatusUnauthorized {
		c.Response().Header().Set(echo.HeaderWWWAuthenticate, "Bearer")
	}
	// Gagal menulis berarti client sudah pergi; status tetap tercatat di log.
	_ = c.Blob(status, "application/problem+json", body)
}
