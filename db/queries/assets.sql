-- name: GetAsset :one
SELECT * FROM assets
WHERE user_id = $1 AND id = $2;

-- name: ListAssetChanges :many
SELECT * FROM assets
WHERE user_id = sqlc.arg(user_id) AND revision > sqlc.arg(after)
ORDER BY revision
LIMIT sqlc.arg(max_rows);

-- name: UpsertAsset :exec
INSERT INTO assets (user_id, id, name, kind, currency, opening_balance_minor, icon, revision, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id, id) DO UPDATE SET
  name                  = excluded.name,
  kind                  = excluded.kind,
  currency              = excluded.currency,
  opening_balance_minor = excluded.opening_balance_minor,
  icon                  = excluded.icon,
  revision              = excluded.revision,
  created_at            = excluded.created_at,
  updated_at            = now(),
  deleted_at            = NULL;

-- name: DeleteAsset :exec
-- Teks bebas dikosongkan; name diisi "-" karena tidak boleh kosong.
UPDATE assets
SET name = '-', icon = NULL, revision = $3, updated_at = now(), deleted_at = now()
WHERE user_id = $1 AND id = $2;

-- name: AssetInUse :one
SELECT (
  EXISTS (SELECT 1 FROM transactions t
    WHERE t.user_id = sqlc.arg(user_id) AND t.deleted_at IS NULL
      AND (t.asset_id = sqlc.arg(id)::text OR t.to_asset_id = sqlc.arg(id)::text))
  OR EXISTS (SELECT 1 FROM recurring_items r
    WHERE r.user_id = sqlc.arg(user_id) AND r.deleted_at IS NULL AND r.asset_id = sqlc.arg(id)::text)
)::boolean;

-- name: AssetHasHistory :one
-- Termasuk yang sudah dihapus: kalau dipulihkan, nominalnya tetap dalam mata uang lama.
SELECT (
  EXISTS (SELECT 1 FROM transactions t
    WHERE t.user_id = sqlc.arg(user_id)
      AND (t.asset_id = sqlc.arg(id)::text OR t.to_asset_id = sqlc.arg(id)::text))
  OR EXISTS (SELECT 1 FROM recurring_items r
    WHERE r.user_id = sqlc.arg(user_id) AND r.asset_id = sqlc.arg(id)::text)
)::boolean;
