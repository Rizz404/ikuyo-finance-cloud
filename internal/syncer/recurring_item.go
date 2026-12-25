package syncer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

type recurringItems struct{}

func recurringItemRecord(row database.RecurringItem) record {
	return record{
		id:       row.ID,
		revision: row.Revision,
		deleted:  row.DeletedAt.Valid,
		data: api.RecurringItemData{
			GroupId:     row.GroupID,
			AssetId:     row.AssetID,
			CategoryId:  row.CategoryID,
			Kind:        api.EntryKind(row.Kind),
			AmountMinor: row.AmountMinor,
			Description: row.Description,
			IsActive:    row.IsActive,
			SortOrder:   row.SortOrder,
			CreatedAt:   row.CreatedAt.UTC(),
		},
	}
}

func (recurringItems) find(ctx context.Context, s scope, id string) (*record, error) {
	row, err := s.q.GetRecurringItem(ctx, database.GetRecurringItemParams{UserID: s.userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := recurringItemRecord(row)
	return &r, nil
}

func (recurringItems) changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error) {
	rows, err := s.q.ListRecurringItemChanges(ctx, database.ListRecurringItemChangesParams{UserID: s.userID, After: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	records := make([]record, len(rows))
	for i, row := range rows {
		records[i] = recurringItemRecord(row)
	}
	return records, nil
}

func (recurringItems) decode(_ string, data any) (payload, api.MutationResultCode) {
	var item recurringItemPayload
	if !decodeData("RecurringItemData", data, &item.data) {
		return nil, api.InvalidData
	}
	var ok bool
	if item.data.CreatedAt, ok = instant(item.data.CreatedAt); !ok {
		return nil, api.InvalidData
	}
	return item, ""
}

// Item boleh dihapus walau sudah menghasilkan transaksi.
func (recurringItems) inUse(context.Context, scope, string) (bool, error) { return false, nil }

func (recurringItems) remove(ctx context.Context, s scope, current record, revision int64) error {
	return s.q.DeleteRecurringItem(ctx, database.DeleteRecurringItemParams{UserID: s.userID, ID: current.id, Revision: revision})
}

type recurringItemPayload struct{ data api.RecurringItemData }

func (item recurringItemPayload) duplicates(current record) bool {
	mine, theirs := item.data, current.data.(api.RecurringItemData)
	mine.CreatedAt, theirs.CreatedAt = time.Time{}, time.Time{}
	return !current.deleted && sameJSON(mine, theirs)
}

func (item recurringItemPayload) check(ctx context.Context, s scope, _ string, _ *record) (api.MutationResultCode, error) {
	d := item.data
	group, err := s.q.GetRecurringGroup(ctx, database.GetRecurringGroupParams{UserID: s.userID, ID: d.GroupId})
	if code, err := reference(group.DeletedAt.Valid, err); code != "" || err != nil {
		return code, err
	}
	if code, err := s.assetRef(ctx, d.AssetId); code != "" || err != nil {
		return code, err
	}
	return s.categoryRef(ctx, d.CategoryId, string(d.Kind))
}

func (item recurringItemPayload) save(ctx context.Context, s scope, id string, revision int64) error {
	d := item.data
	return s.q.UpsertRecurringItem(ctx, database.UpsertRecurringItemParams{
		UserID:      s.userID,
		ID:          id,
		GroupID:     d.GroupId,
		AssetID:     d.AssetId,
		CategoryID:  d.CategoryId,
		Kind:        string(d.Kind),
		AmountMinor: d.AmountMinor,
		Description: d.Description,
		IsActive:    d.IsActive,
		SortOrder:   d.SortOrder,
		Revision:    revision,
		CreatedAt:   d.CreatedAt,
	})
}
