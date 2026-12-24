package server

import (
	"context"
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
)

func (h *handler) GetHealth(c *echo.Context) error {
	ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
	defer cancel()
	if err := h.db.Ping(ctx); err != nil {
		return newError(http.StatusServiceUnavailable, api.Unavailable, err)
	}
	return c.JSON(http.StatusOK, map[string]any{"status": api.Ok})
}
