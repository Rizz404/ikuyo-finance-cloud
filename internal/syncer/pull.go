package syncer

import (
	"cmp"
	"context"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

type Page struct {
	Changes   []api.Change `json:"changes"`
	NextAfter int64        `json:"next_after"`
	HasMore   bool         `json:"has_more"`
}

// Pull membaca semua tabel dari satu snapshot. Tanpa itu, push yang selesai di
// tengah pembacaan bisa membuat revisi lebih rendah terlewat.
func (s *Service) Pull(ctx context.Context, userID uuid.UUID, after int64, limit int) (Page, error) {
	var records []record
	options := pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}
	err := pgx.BeginTxFunc(ctx, s.db, options, func(tx pgx.Tx) error {
		sc := scope{q: database.New(tx), userID: userID}
		// Satu baris lebih dari limit per tabel cukup untuk mengisi halaman
		// gabungan dan mengisi has_more.
		for _, e := range entities {
			rows, err := e.changes(ctx, sc, after, int32(limit)+1)
			if err != nil {
				return err
			}
			records = append(records, rows...)
		}
		return nil
	})
	if err != nil {
		return Page{}, err
	}

	slices.SortFunc(records, func(a, b record) int { return cmp.Compare(a.revision, b.revision) })
	page := Page{Changes: []api.Change{}, NextAfter: after, HasMore: len(records) > limit}
	for _, r := range records[:min(limit, len(records))] {
		change, err := r.change()
		if err != nil {
			return Page{}, err
		}
		page.Changes = append(page.Changes, change)
		page.NextAfter = r.revision
	}
	return page, nil
}
