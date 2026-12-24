package syncer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

// scope adalah query dalam satu transaksi database untuk satu pengguna.
type scope struct {
	q      *database.Queries
	userID uuid.UUID
	quota  *quota // hanya terisi saat push
}

func (s scope) checkEpoch(ctx context.Context, epoch uuid.UUID) error {
	current, err := s.q.GetSyncEpoch(ctx)
	if err == nil && epoch != current {
		err = ErrEpochMismatch
	}
	return err
}

// reference menilai hasil pencarian data yang dirujuk.
func reference(deleted bool, err error) (api.MutationResultCode, error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return api.MissingReference, nil
	case err != nil:
		return "", err
	case deleted:
		return api.DeletedReference, nil
	}
	return "", nil
}

func (s scope) assetRef(ctx context.Context, id string) (api.MutationResultCode, error) {
	row, err := s.q.GetAsset(ctx, database.GetAssetParams{UserID: s.userID, ID: id})
	return reference(row.DeletedAt.Valid, err)
}

// categoryRef juga memastikan jenisnya sama. id nil berarti tanpa kategori.
func (s scope) categoryRef(ctx context.Context, id *string, kind string) (api.MutationResultCode, error) {
	if id == nil {
		return "", nil
	}
	row, err := s.q.GetCategory(ctx, database.GetCategoryParams{UserID: s.userID, ID: *id})
	code, err := reference(row.DeletedAt.Valid, err)
	if code == "" && err == nil && row.Kind != kind {
		code = api.InvalidData
	}
	return code, err
}

// entity adalah satu jenis data yang bisa disinkronkan. Menambah jenis baru
// berarti mengisi interface ini, mendaftarkannya di entities, dan menambah
// kasus di record.change.
type entity interface {
	// find mengembalikan nil kalau ID itu tidak pernah ada.
	find(ctx context.Context, s scope, id string) (*record, error)
	changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error)
	// decode memeriksa semua yang bisa dinilai tanpa membaca database. Kode ""
	// berarti data sah.
	decode(id string, data any) (payload, api.MutationResultCode)
	inUse(ctx context.Context, s scope, id string) (bool, error)
	remove(ctx context.Context, s scope, current record, revision int64) error
}

// payload adalah isi upsert yang sudah lolos decode.
type payload interface {
	// duplicates berarti perubahan ini sudah diwakili oleh data di server.
	duplicates(current record) bool
	// check mengembalikan kode penolakan, atau "" kalau boleh disimpan.
	check(ctx context.Context, s scope, id string, current *record) (api.MutationResultCode, error)
	save(ctx context.Context, s scope, id string, revision int64) error
}

// Urutan ini juga urutan query di pull.
var entities = []struct {
	kind api.EntityType
	entity
}{
	{api.EntityTypeAsset, assets{}},
	{api.EntityTypeCategory, categories{}},
	{api.EntityTypeRecurringGroup, recurringGroups{}},
	{api.EntityTypeRecurringItem, recurringItems{}},
	{api.EntityTypeTransaction, transactions{}},
	{api.EntityTypeBudget, budgets{}},
}

func lookup(kind api.EntityType) (entity, bool) {
	for _, e := range entities {
		if e.kind == kind {
			return e.entity, true
		}
	}
	return nil, false
}

// sameJSON membandingkan isi seperti yang dilihat client. created_at harus
// dikosongkan dulu oleh pemanggil karena berbeda di tiap instalasi.
func sameJSON(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

type record struct {
	id       string
	revision int64
	deleted  bool
	data     any // salah satu tipe api.*Data
}

// change tidak menyertakan data untuk baris yang sudah dihapus.
func (r record) change() (api.Change, error) {
	var out api.Change
	var err error
	switch data := r.data.(type) {
	case api.AssetData:
		c := api.AssetChange{Id: r.id, Revision: r.revision, Deleted: r.deleted}
		if !r.deleted {
			c.Data = &data
		}
		err = out.FromAssetChange(c)
	case api.CategoryData:
		c := api.CategoryChange{Id: r.id, Revision: r.revision, Deleted: r.deleted}
		if !r.deleted {
			c.Data = &data
		}
		err = out.FromCategoryChange(c)
	case api.RecurringGroupData:
		c := api.RecurringGroupChange{Id: r.id, Revision: r.revision, Deleted: r.deleted}
		if !r.deleted {
			c.Data = &data
		}
		err = out.FromRecurringGroupChange(c)
	case api.RecurringItemData:
		c := api.RecurringItemChange{Id: r.id, Revision: r.revision, Deleted: r.deleted}
		if !r.deleted {
			c.Data = &data
		}
		err = out.FromRecurringItemChange(c)
	case api.TransactionData:
		c := api.TransactionChange{Id: r.id, Revision: r.revision, Deleted: r.deleted}
		if !r.deleted {
			c.Data = &data
		}
		err = out.FromTransactionChange(c)
	case api.BudgetData:
		c := api.BudgetChange{Id: r.id, Revision: r.revision, Deleted: r.deleted}
		if !r.deleted {
			c.Data = &data
		}
		err = out.FromBudgetChange(c)
	default:
		err = fmt.Errorf("jenis data tidak dikenal: %T", r.data)
	}
	return out, err
}
