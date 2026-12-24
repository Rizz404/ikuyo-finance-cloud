package syncer

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

type categories struct{}

func categoryRecord(row database.Category) record {
	return record{
		id:       row.ID,
		revision: row.Revision,
		deleted:  row.DeletedAt.Valid,
		data: api.CategoryData{
			ParentId:  row.ParentID,
			Name:      row.Name,
			Kind:      api.EntryKind(row.Kind),
			Icon:      row.Icon,
			Color:     row.Color,
			CreatedAt: row.CreatedAt.UTC(),
		},
	}
}

func (categories) find(ctx context.Context, s scope, id string) (*record, error) {
	row, err := s.q.GetCategory(ctx, database.GetCategoryParams{UserID: s.userID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r := categoryRecord(row)
	return &r, nil
}

func (categories) changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error) {
	rows, err := s.q.ListCategoryChanges(ctx, database.ListCategoryChangesParams{UserID: s.userID, After: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	records := make([]record, len(rows))
	for i, row := range rows {
		records[i] = categoryRecord(row)
	}
	return records, nil
}

func (categories) decode(_ string, data any) (payload, api.MutationResultCode) {
	var c categoryPayload
	if !decodeData("CategoryData", data, &c.data) {
		return nil, api.InvalidData
	}
	var ok bool
	if c.data.CreatedAt, ok = instant(c.data.CreatedAt); !ok {
		return nil, api.InvalidData
	}
	return c, ""
}

func (categories) inUse(ctx context.Context, s scope, id string) (bool, error) {
	children, err := s.q.CategoryHasChildren(ctx, database.CategoryHasChildrenParams{UserID: s.userID, ID: id})
	if err != nil || children {
		return children, err
	}
	return s.q.CategoryInUse(ctx, database.CategoryInUseParams{UserID: s.userID, ID: id})
}

func (categories) remove(ctx context.Context, s scope, current record, revision int64) error {
	return s.q.DeleteCategory(ctx, database.DeleteCategoryParams{UserID: s.userID, ID: current.id, Revision: revision})
}

type categoryPayload struct{ data api.CategoryData }

func (c categoryPayload) duplicates(current record) bool {
	mine, theirs := c.data, current.data.(api.CategoryData)
	mine.CreatedAt, theirs.CreatedAt = time.Time{}, time.Time{}
	return !current.deleted && sameJSON(mine, theirs)
}

func (c categoryPayload) check(ctx context.Context, s scope, id string, current *record) (api.MutationResultCode, error) {
	if parentID := c.data.ParentId; parentID != nil {
		if *parentID == id {
			return api.InvalidData, nil
		}
		parent, err := s.q.GetCategory(ctx, database.GetCategoryParams{UserID: s.userID, ID: *parentID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return api.MissingReference, nil
		case err != nil:
			return "", err
		case parent.DeletedAt.Valid:
			return api.DeletedReference, nil
		// Hanya satu tingkat, dan jenisnya sama dengan induk.
		case parent.ParentID != nil || parent.Kind != string(c.data.Kind):
			return api.InvalidData, nil
		}
	}

	if current == nil {
		return "", nil
	}
	kindChanged := current.data.(api.CategoryData).Kind != c.data.Kind
	// Induk yang punya anak tidak boleh ganti jenis atau menjadi anak.
	if kindChanged || c.data.ParentId != nil {
		children, err := s.q.CategoryHasChildren(ctx, database.CategoryHasChildrenParams{UserID: s.userID, ID: id})
		if err != nil {
			return "", err
		}
		if children {
			return api.InUse, nil
		}
	}
	if !kindChanged {
		return "", nil
	}
	// Jenis transaksi dan item otomatis harus tetap sama dengan kategorinya.
	used, err := s.q.CategoryInUse(ctx, database.CategoryInUseParams{UserID: s.userID, ID: id})
	if err != nil || !used {
		return "", err
	}
	return api.InUse, nil
}

func (c categoryPayload) save(ctx context.Context, s scope, id string, revision int64) error {
	return s.q.UpsertCategory(ctx, database.UpsertCategoryParams{
		UserID:    s.userID,
		ID:        id,
		ParentID:  c.data.ParentId,
		Name:      c.data.Name,
		Kind:      string(c.data.Kind),
		Icon:      c.data.Icon,
		Color:     c.data.Color,
		Revision:  revision,
		CreatedAt: c.data.CreatedAt,
	})
}
