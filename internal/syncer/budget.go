package syncer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

type budgets struct{}

func budgetRecord(row database.Budget) record {
	return record{
		id:       row.ID,
		revision: row.Revision,
		deleted:  row.DeletedAt.Valid,
		data: api.BudgetData{
			CategoryId:  row.CategoryID,
			Currency:    api.CurrencyCode(row.Currency),
			AmountMinor: row.AmountMinor,
			Period:      api.BudgetDataPeriod(row.Period),
			StartOn:     fromOptionalDate(row.StartOn),
			EndOn:       fromOptionalDate(row.EndOn),
			CreatedAt:   row.CreatedAt.UTC(),
		},
	}
}

func (budgets) find(ctx context.Context, s scope, id string) (*record, error) {
	row, err := s.q.GetBudget(ctx, database.GetBudgetParams{UserID: s.userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := budgetRecord(row)
	return &r, nil
}

func (budgets) changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error) {
	rows, err := s.q.ListBudgetChanges(ctx, database.ListBudgetChangesParams{UserID: s.userID, After: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	records := make([]record, len(rows))
	for i, row := range rows {
		records[i] = budgetRecord(row)
	}
	return records, nil
}

func (budgets) decode(_ string, data any) (payload, api.MutationResultCode) {
	var b budgetPayload
	if !decodeData("BudgetData", data, &b.data) {
		return nil, api.InvalidData
	}
	d := &b.data
	var ok bool
	if d.CreatedAt, ok = instant(d.CreatedAt); !ok {
		return nil, api.InvalidData
	}
	switch {
	case d.StartOn != nil && !realYear(d.StartOn.Time), d.EndOn != nil && !realYear(d.EndOn.Time):
		return nil, api.InvalidData
	case d.Period == api.BudgetDataPeriodCustom && (d.StartOn == nil || d.EndOn == nil):
		return nil, api.InvalidData
	case d.StartOn != nil && d.EndOn != nil && d.EndOn.Time.Before(d.StartOn.Time):
		return nil, api.InvalidData
	}
	return b, ""
}

func (budgets) inUse(context.Context, scope, string) (bool, error) { return false, nil }

func (budgets) remove(ctx context.Context, s scope, current record, revision int64) error {
	return s.q.DeleteBudget(ctx, database.DeleteBudgetParams{UserID: s.userID, ID: current.id, Revision: revision})
}

type budgetPayload struct{ data api.BudgetData }

func (b budgetPayload) duplicates(current record) bool {
	mine, theirs := b.data, current.data.(api.BudgetData)
	mine.CreatedAt, theirs.CreatedAt = time.Time{}, time.Time{}
	return !current.deleted && sameJSON(mine, theirs)
}

func (b budgetPayload) check(ctx context.Context, s scope, _ string, _ *record) (api.MutationResultCode, error) {
	category, err := s.q.GetCategory(ctx, database.GetCategoryParams{UserID: s.userID, ID: b.data.CategoryId})
	return reference(category.DeletedAt.Valid, err)
}

func (b budgetPayload) save(ctx context.Context, s scope, id string, revision int64) error {
	d := b.data
	return s.q.UpsertBudget(ctx, database.UpsertBudgetParams{
		UserID:      s.userID,
		ID:          id,
		CategoryID:  d.CategoryId,
		Currency:    string(d.Currency),
		AmountMinor: d.AmountMinor,
		Period:      string(d.Period),
		StartOn:     optionalDate(d.StartOn),
		EndOn:       optionalDate(d.EndOn),
		Revision:    revision,
		CreatedAt:   d.CreatedAt,
	})
}
