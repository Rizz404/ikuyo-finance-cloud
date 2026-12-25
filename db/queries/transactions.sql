-- name: GetTransaction :one
SELECT * FROM transactions
WHERE user_id = $1 AND id = $2;

-- name: ListTransactionChanges :many
SELECT * FROM transactions
WHERE user_id = sqlc.arg(user_id) AND revision > sqlc.arg(after)
ORDER BY revision
LIMIT sqlc.arg(max_rows);

-- name: CountActiveTransactions :one
SELECT count(*) FROM transactions
WHERE user_id = $1 AND deleted_at IS NULL;

-- name: UpsertTransaction :exec
-- recurring_item_id dan scheduled_for sengaja tidak ikut diubah.
INSERT INTO transactions (
  user_id, id, kind, asset_id, amount_minor, category_id, is_adjustment,
  occurred_at, occurred_on, description, recurring_item_id, scheduled_for, revision, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (user_id, id) DO UPDATE SET
  kind          = excluded.kind,
  asset_id      = excluded.asset_id,
  amount_minor  = excluded.amount_minor,
  category_id   = excluded.category_id,
  is_adjustment = excluded.is_adjustment,
  occurred_at   = excluded.occurred_at,
  occurred_on   = excluded.occurred_on,
  description   = excluded.description,
  revision      = excluded.revision,
  created_at    = excluded.created_at,
  updated_at    = now(),
  deleted_at    = NULL;

-- name: DeleteTransaction :exec
UPDATE transactions
SET description = NULL, revision = $3, updated_at = now(), deleted_at = now()
WHERE user_id = $1 AND id = $2;
