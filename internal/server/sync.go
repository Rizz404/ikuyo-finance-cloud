package server

import (
	"errors"
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/syncer"
)

const (
	defaultPullLimit = 500
	maxPullLimit     = 1000
)

func (h *handler) PushChanges(c *echo.Context) error {
	var body any
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	mutations, ok := syncer.ParsePush(body)
	if !ok {
		return newError(http.StatusBadRequest, api.InvalidRequest, nil)
	}

	results, err := h.sync.Push(c.Request().Context(), userID(c), mutations)
	if errors.Is(err, syncer.ErrPendingDeletion) {
		return newError(http.StatusForbidden, api.AccountPendingDeletion, nil)
	}
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, map[string]any{"results": results})
}

func (h *handler) PullChanges(c *echo.Context, params api.PullChangesParams) error {
	after, limit := int64(0), defaultPullLimit
	if params.After != nil {
		after = *params.After
	}
	if params.Limit != nil {
		limit = *params.Limit
	}
	if after < 0 || limit < 1 || limit > maxPullLimit {
		return newError(http.StatusBadRequest, api.InvalidRequest, nil)
	}

	page, err := h.sync.Pull(c.Request().Context(), userID(c), after, limit)
	if err != nil {
		return err
	}
	return c.JSON(http.StatusOK, page)
}
