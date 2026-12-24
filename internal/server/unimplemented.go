package server

import (
	"net/http"

	"github.com/labstack/echo/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
)

func notImplemented() error {
	return newError(http.StatusNotImplemented, api.NotImplemented, nil)
}

func (h *handler) RequestAccountDeletion(*echo.Context) error { return notImplemented() }
func (h *handler) CancelAccountDeletion(*echo.Context) error  { return notImplemented() }
func (h *handler) ExportData(*echo.Context) error             { return notImplemented() }
func (h *handler) PushChanges(*echo.Context) error            { return notImplemented() }
func (h *handler) ListAssets(*echo.Context) error             { return notImplemented() }
func (h *handler) ListCategories(*echo.Context) error         { return notImplemented() }
func (h *handler) ListRecurringGroups(*echo.Context) error    { return notImplemented() }
func (h *handler) GetExchangeRates(*echo.Context) error       { return notImplemented() }

func (h *handler) PullChanges(*echo.Context, api.PullChangesParams) error { return notImplemented() }

func (h *handler) ListTransactions(*echo.Context, api.ListTransactionsParams) error {
	return notImplemented()
}

func (h *handler) ListBudgets(*echo.Context, api.ListBudgetsParams) error { return notImplemented() }

func (h *handler) GetStatistics(*echo.Context, api.GetStatisticsParams) error {
	return notImplemented()
}
