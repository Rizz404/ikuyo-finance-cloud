package syncer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

type assets struct{}

func assetRecord(row database.Asset) record {
	return record{
		id:       row.ID,
		revision: row.Revision,
		deleted:  row.DeletedAt.Valid,
		data: api.AssetData{
			Name:                row.Name,
			Kind:                api.AssetDataKind(row.Kind),
			Currency:            api.CurrencyCode(row.Currency),
			OpeningBalanceMinor: row.OpeningBalanceMinor,
			Icon:                row.Icon,
			CreatedAt:           row.CreatedAt.UTC(),
		},
	}
}

func (assets) find(ctx context.Context, s scope, id string) (*record, error) {
	row, err := s.q.GetAsset(ctx, database.GetAssetParams{UserID: s.userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := assetRecord(row)
	return &r, nil
}

func (assets) changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error) {
	rows, err := s.q.ListAssetChanges(ctx, database.ListAssetChangesParams{UserID: s.userID, After: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	records := make([]record, len(rows))
	for i, row := range rows {
		records[i] = assetRecord(row)
	}
	return records, nil
}

func (assets) decode(_ string, data any) (payload, api.MutationResultCode) {
	var a assetPayload
	if !decodeData("AssetData", data, &a.data) {
		return nil, api.InvalidData
	}
	var ok bool
	if a.data.CreatedAt, ok = instant(a.data.CreatedAt); !ok {
		return nil, api.InvalidData
	}
	return a, ""
}

func (assets) inUse(ctx context.Context, s scope, id string) (bool, error) {
	return s.q.AssetInUse(ctx, database.AssetInUseParams{UserID: s.userID, ID: id})
}

func (assets) remove(ctx context.Context, s scope, current record, revision int64) error {
	return s.q.DeleteAsset(ctx, database.DeleteAssetParams{UserID: s.userID, ID: current.id, Revision: revision})
}

type assetPayload struct{ data api.AssetData }

func (a assetPayload) duplicates(current record) bool {
	mine, theirs := a.data, current.data.(api.AssetData)
	mine.CreatedAt, theirs.CreatedAt = time.Time{}, time.Time{}
	return !current.deleted && sameJSON(mine, theirs)
}

func (a assetPayload) check(ctx context.Context, s scope, id string, current *record) (api.MutationResultCode, error) {
	if current == nil || current.data.(api.AssetData).Currency == a.data.Currency {
		return "", nil
	}
	used, err := s.q.AssetHasHistory(ctx, database.AssetHasHistoryParams{UserID: s.userID, ID: id})
	if err != nil || !used {
		return "", err
	}
	return api.InUse, nil
}

func (a assetPayload) save(ctx context.Context, s scope, id string, revision int64) error {
	return s.q.UpsertAsset(ctx, database.UpsertAssetParams{
		UserID:              s.userID,
		ID:                  id,
		Name:                a.data.Name,
		Kind:                string(a.data.Kind),
		Currency:            string(a.data.Currency),
		OpeningBalanceMinor: a.data.OpeningBalanceMinor,
		Icon:                a.data.Icon,
		Revision:            revision,
		CreatedAt:           a.data.CreatedAt,
	})
}
