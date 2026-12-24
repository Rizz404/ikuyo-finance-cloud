package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/labstack/echo/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

const (
	transactionLimit = 50_000
	deletionGrace    = 7 * 24 * time.Hour
)

func (h *handler) GetMe(c *echo.Context) error {
	user, err := h.queries.GetUser(c.Request().Context(), userID(c))
	if err != nil {
		return err
	}
	me := api.Me{
		Id:               user.ID,
		MainCurrency:     api.CurrencyCode(user.MainCurrency),
		Revision:         user.Revision,
		TransactionCount: int(user.TransactionCount),
		TransactionLimit: transactionLimit,
	}
	if user.DeletionRequestedAt.Valid {
		at := user.DeletionRequestedAt.Time.Add(deletionGrace).UTC()
		me.DeletionScheduledAt = &at
	}
	return c.JSON(http.StatusOK, me)
}

func (h *handler) UpdateMe(c *echo.Context) error {
	// Map, bukan struct: encoding/json mencocokkan nama field struct tanpa
	// membedakan huruf besar, sedangkan kontrak melarang field lain.
	var body map[string]api.CurrencyCode
	if err := decodeJSON(c, &body); err != nil {
		return err
	}
	currency := body["main_currency"]
	if len(body) != 1 || !currency.Valid() {
		return newError(http.StatusBadRequest, api.InvalidRequest, nil)
	}

	updated, err := h.queries.UpdateMainCurrency(c.Request().Context(), database.UpdateMainCurrencyParams{
		ID:           userID(c),
		MainCurrency: string(currency),
	})
	if err != nil {
		return err
	}
	// Barisnya pasti ada, jadi nol berarti akun sedang menunggu dihapus.
	if updated == 0 {
		return newError(http.StatusForbidden, api.AccountPendingDeletion, nil)
	}
	return h.GetMe(c)
}

// decodeJSON membaca tepat satu nilai JSON.
func decodeJSON(c *echo.Context, into any) error {
	invalid := func(err error) error {
		var tooLarge echo.HTTPStatusCoder
		if errors.As(err, &tooLarge) {
			return err
		}
		return newError(http.StatusBadRequest, api.InvalidRequest, err)
	}

	mediaType, _, err := mime.ParseMediaType(c.Request().Header.Get(echo.HeaderContentType))
	if err != nil || mediaType != echo.MIMEApplicationJSON {
		return newError(http.StatusBadRequest, api.InvalidRequest, err)
	}
	decoder := json.NewDecoder(c.Request().Body)
	// Angka dibiarkan apa adanya supaya integer besar tidak kehilangan presisi.
	decoder.UseNumber()
	if err := decoder.Decode(into); err != nil {
		return invalid(err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return invalid(err)
	}
	return nil
}
