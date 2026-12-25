// Package syncer menerapkan push dan pull sesuai docs/api-sync.md.
package syncer

import (
	"bytes"
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Rizz404/ikuyo-finance-cloud/internal/api"
	"github.com/Rizz404/ikuyo-finance-cloud/internal/database"
)

var (
	// ErrPendingDeletion berarti data akun hanya boleh dibaca.
	ErrPendingDeletion = errors.New("akun menunggu dihapus")
	// ErrEpochMismatch berarti revisi yang dipegang client berasal dari database
	// sebelum dipulihkan.
	ErrEpochMismatch = errors.New("sync_epoch sudah diganti")
)

type Service struct {
	db               *pgxpool.Pool
	transactionLimit int64
}

func New(db *pgxpool.Pool, transactionLimit int) *Service {
	return &Service{db: db, transactionLimit: int64(transactionLimit)}
}

// Push memproses perubahan berurutan dalam satu transaksi. Penolakan hanya
// berlaku untuk perubahan itu; error yang dikembalikan membatalkan semuanya.
func (s *Service) Push(ctx context.Context, userID uuid.UUID, request PushRequest) ([]api.MutationResult, error) {
	results := make([]api.MutationResult, 0, len(request.Mutations))
	// Read committed: setelah mendapat kunci, push harus melihat hasil push sebelumnya.
	options := pgx.TxOptions{IsoLevel: pgx.ReadCommitted}
	err := pgx.BeginTxFunc(ctx, s.db, options, func(tx pgx.Tx) error {
		sc := scope{q: database.New(tx), userID: userID, quota: &quota{limit: s.transactionLimit}}

		if err := sc.checkEpoch(ctx, request.Epoch); err != nil {
			return err
		}
		// Kunci dipegang sampai commit, jadi revisi satu pengguna selalu terlihat berurutan.
		user, err := sc.q.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		if user.DeletionRequestedAt.Valid {
			return ErrPendingDeletion
		}

		revision := user.Revision
		for _, m := range request.Mutations {
			result, err := apply(ctx, sc, m, &revision)
			if err != nil {
				return err
			}
			results = append(results, result)
		}
		if revision == user.Revision {
			return nil
		}
		return sc.q.SetUserRevision(ctx, database.SetUserRevisionParams{ID: userID, Revision: revision})
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// apply menaikkan revision hanya kalau perubahan diterima. Semua aturan
// diperiksa sebelum menulis, jadi penolakan tidak meninggalkan jejak.
func apply(ctx context.Context, s scope, m Mutation, revision *int64) (api.MutationResult, error) {
	result := api.MutationResult{MutationId: m.ID}
	applied := func(at int64) (api.MutationResult, error) {
		result.Status, result.Revision = api.Applied, &at
		return result, nil
	}
	rejected := func(code api.MutationResultCode) (api.MutationResult, error) {
		result.Status, result.Code = api.Rejected, &code
		return result, nil
	}
	answer := func(status api.MutationResultStatus, server record) (api.MutationResult, error) {
		change, err := server.change()
		result.Status, result.Server = status, &change
		return result, err
	}

	previous, err := s.q.GetAppliedMutation(ctx, database.GetAppliedMutationParams{UserID: s.userID, MutationID: m.ID})
	switch {
	case err == nil && bytes.Equal(previous.RequestHash, m.hash):
		return applied(previous.Revision)
	case err == nil:
		return rejected(api.MutationReused)
	case !errors.Is(err, pgx.ErrNoRows):
		return result, err
	}

	kind, ok := lookup(m.Entity)
	if !ok {
		return rejected(api.NotSupported)
	}
	var data payload
	if m.Operation == api.Upsert {
		decoded, code := kind.decode(m.EntityID, m.data)
		if code != "" {
			return rejected(code)
		}
		data = decoded
	} else if m.hasData {
		return rejected(api.InvalidData)
	}

	current, err := kind.find(ctx, s, m.EntityID)
	if err != nil {
		return result, err
	}
	switch {
	case current == nil && data == nil:
		// Menghapus yang tidak pernah ada: tujuannya sudah tercapai, tanpa revisi baru.
		result.Status = api.Applied
		return result, nil
	case current == nil && m.BaseRevision != 0:
		// Baris tidak pernah dihapus permanen, jadi revisi ini tidak mungkin benar.
		return rejected(api.InvalidData)
	case current != nil && m.BaseRevision != current.revision:
		same := data == nil && current.deleted || data != nil && data.duplicates(*current)
		if m.BaseRevision == 0 && same {
			return answer(api.AlreadyExists, *current)
		}
		return answer(api.Conflict, *current)
	}

	next := *revision + 1
	if data != nil {
		code, err := data.check(ctx, s, m.EntityID, current)
		if err != nil {
			return result, err
		}
		if code != "" {
			return rejected(code)
		}
		if err := data.save(ctx, s, m.EntityID, next); err != nil {
			return result, err
		}
	} else {
		if !current.deleted {
			used, err := kind.inUse(ctx, s, m.EntityID)
			if err != nil {
				return result, err
			}
			if used {
				return rejected(api.InUse)
			}
		}
		if err := kind.remove(ctx, s, *current, next); err != nil {
			return result, err
		}
	}

	if err := s.q.InsertAppliedMutation(ctx, database.InsertAppliedMutationParams{
		UserID:      s.userID,
		MutationID:  m.ID,
		RequestHash: m.hash,
		Revision:    next,
	}); err != nil {
		return result, err
	}
	*revision = next
	return applied(next)
}
