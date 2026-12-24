package syncer

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

// scope adalah query dalam satu transaksi database untuk satu pengguna.
type scope struct {
	q      *database.Queries
	userID uuid.UUID
}

func (s scope) checkEpoch(ctx context.Context, epoch uuid.UUID) error {
	current, err := s.q.GetSyncEpoch(ctx)
	if err == nil && epoch != current {
		err = ErrEpochMismatch
	}
	return err
}

// entity adalah satu jenis data yang bisa disinkronkan. Menambah jenis baru
// berarti mengisi interface ini, mendaftarkannya di entities, dan menambah
// kasus di record.change.
type entity interface {
	// find mengembalikan nil kalau ID itu tidak pernah ada.
	find(ctx context.Context, s scope, id string) (*record, error)
	changes(ctx context.Context, s scope, after int64, limit int32) ([]record, error)
	// decode mengembalikan false kalau data melanggar skema.
	decode(data any) (payload, bool)
	inUse(ctx context.Context, s scope, id string) (bool, error)
	remove(ctx context.Context, s scope, id string, revision int64) error
}

// payload adalah isi upsert yang sudah lolos skema.
type payload interface {
	// sameContent mengabaikan created_at, yang berbeda di tiap instalasi.
	sameContent(data any) bool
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
}

func lookup(kind api.EntityType) (entity, bool) {
	for _, e := range entities {
		if e.kind == kind {
			return e.entity, true
		}
	}
	return nil, false
}

type record struct {
	id       string
	revision int64
	deleted  bool
	data     any // api.AssetData atau api.CategoryData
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
	default:
		err = fmt.Errorf("jenis data tidak dikenal: %T", r.data)
	}
	return out, err
}
