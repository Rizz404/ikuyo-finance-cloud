package syncer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

type transactions struct{}

func transactionRecord(row database.Transaction) record {
	data := api.TransactionData{
		Kind:            api.TransactionKind(row.Kind),
		AssetId:         row.AssetID,
		AmountMinor:     row.AmountMinor,
		ToAssetId:       row.ToAssetID,
		CategoryId:      row.CategoryID,
		IsAdjustment:    row.IsAdjustment,
		OccurredAt:      row.OccurredAt.UTC(),
		OccurredOn:      fromDate(row.OccurredOn),
		Description:     row.Description,
		RecurringItemId: row.RecurringItemID,
		CreatedAt:       row.CreatedAt.UTC(),
	}
	if row.ToAmountMinor.Valid {
		data.ToAmountMinor = &row.ToAmountMinor.Int64
	}
	if row.ScheduledFor.Valid {
		scheduled := row.ScheduledFor.Time.Format(localLayout)
		data.ScheduledFor = &scheduled
	}
	return record{id: row.ID, revision: row.Revision, deleted: row.DeletedAt.Valid, data: data}
}

func (transactions) find(ctx context.Context, s scope, id string) (*record, error) {
	row, err := s.q.GetTransaction(ctx, database.GetTransactionParams{UserID: s.userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := transactionRecord(row)
	return &r, nil
}

func (transactions) changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error) {
	rows, err := s.q.ListTransactionChanges(ctx, database.ListTransactionChangesParams{UserID: s.userID, After: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	records := make([]record, len(rows))
	for i, row := range rows {
		records[i] = transactionRecord(row)
	}
	return records, nil
}

func (transactions) decode(id string, data any) (payload, api.MutationResultCode) {
	var t transactionPayload
	if !decodeData("TransactionData", data, &t.data) {
		return nil, api.InvalidData
	}
	d := &t.data
	if d.Kind == api.TransactionKindTransfer {
		return nil, api.NotSupported
	}
	if d.ToAssetId != nil || d.ToAmountMinor != nil || (d.RecurringItemId == nil) != (d.ScheduledFor == nil) {
		return nil, api.InvalidData
	}

	var okCreated, okOccurred bool
	d.CreatedAt, okCreated = instant(d.CreatedAt)
	d.OccurredAt, okOccurred = instant(d.OccurredAt)
	if !okCreated || !okOccurred || !realYear(d.OccurredOn.Time) {
		return nil, api.InvalidData
	}

	if d.ScheduledFor != nil {
		scheduled, ok := parseLocal(*d.ScheduledFor)
		if !ok || id != RecurringTransactionID(*d.RecurringItemId, *d.ScheduledFor) {
			return nil, api.InvalidData
		}
		t.scheduledFor = pgtype.Timestamp{Time: scheduled, Valid: true}
	}
	return t, ""
}

func (transactions) inUse(context.Context, scope, string) (bool, error) { return false, nil }

func (transactions) remove(ctx context.Context, s scope, current record, revision int64) error {
	if !current.deleted {
		s.quota.release()
	}
	return s.q.DeleteTransaction(ctx, database.DeleteTransactionParams{UserID: s.userID, ID: current.id, Revision: revision})
}

type transactionPayload struct {
	data         api.TransactionData
	scheduledFor pgtype.Timestamp
}

func equalText(a, b *string) bool {
	return a == b || a != nil && b != nil && *a == *b
}

func (t transactionPayload) duplicates(current record) bool {
	mine, theirs := t.data, current.data.(api.TransactionData)
	// Jadwal yang sudah dicatat perangkat lain menang, walau isinya berbeda atau
	// sudah dihapus.
	if mine.RecurringItemId != nil && equalText(mine.RecurringItemId, theirs.RecurringItemId) &&
		equalText(mine.ScheduledFor, theirs.ScheduledFor) {
		return true
	}
	mine.CreatedAt, theirs.CreatedAt = time.Time{}, time.Time{}
	return !current.deleted && sameJSON(mine, theirs)
}

func (t transactionPayload) check(ctx context.Context, s scope, _ string, current *record) (api.MutationResultCode, error) {
	d := t.data
	if current != nil {
		old := current.data.(api.TransactionData)
		if !equalText(old.RecurringItemId, d.RecurringItemId) || !equalText(old.ScheduledFor, d.ScheduledFor) {
			return api.InvalidData, nil
		}
	} else if d.RecurringItemId != nil {
		// Item yang sudah dihapus tetap diterima: perangkat offline bisa membuat
		// transaksinya sebelum tahu item itu dihapus.
		_, err := s.q.GetRecurringItem(ctx, database.GetRecurringItemParams{UserID: s.userID, ID: *d.RecurringItemId})
		if code, err := reference(false, err); code != "" || err != nil {
			return code, err
		}
	}

	if code, err := s.assetRef(ctx, d.AssetId); code != "" || err != nil {
		return code, err
	}
	if code, err := s.categoryRef(ctx, d.CategoryId, string(d.Kind)); code != "" || err != nil {
		return code, err
	}

	// Terakhir, karena slot langsung terpakai.
	if current == nil || current.deleted {
		ok, err := s.takeSlot(ctx)
		if err != nil || !ok {
			return api.QuotaExceeded, err
		}
	}
	return "", nil
}

func (t transactionPayload) save(ctx context.Context, s scope, id string, revision int64) error {
	d := t.data
	return s.q.UpsertTransaction(ctx, database.UpsertTransactionParams{
		UserID:          s.userID,
		ID:              id,
		Kind:            string(d.Kind),
		AssetID:         d.AssetId,
		AmountMinor:     d.AmountMinor,
		CategoryID:      d.CategoryId,
		IsAdjustment:    d.IsAdjustment,
		OccurredAt:      d.OccurredAt,
		OccurredOn:      date(d.OccurredOn),
		Description:     d.Description,
		RecurringItemID: d.RecurringItemId,
		ScheduledFor:    t.scheduledFor,
		Revision:        revision,
		CreatedAt:       d.CreatedAt,
	})
}
