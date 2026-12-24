-- name: GetCategory :one
SELECT * FROM categories
WHERE user_id = $1 AND id = $2;

-- name: ListCategoryChanges :many
SELECT * FROM categories
WHERE user_id = sqlc.arg(user_id) AND revision > sqlc.arg(after)
ORDER BY revision
LIMIT sqlc.arg(max_rows);

-- name: UpsertCategory :exec
INSERT INTO categories (user_id, id, parent_id, name, kind, icon, color, revision, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (user_id, id) DO UPDATE SET
  parent_id  = excluded.parent_id,
  name       = excluded.name,
  kind       = excluded.kind,
  icon       = excluded.icon,
  color      = excluded.color,
  revision   = excluded.revision,
  created_at = excluded.created_at,
  updated_at = now(),
  deleted_at = NULL;

-- name: DeleteCategory :exec
-- Teks bebas dikosongkan; name diisi "-" karena tidak boleh kosong.
UPDATE categories
SET name = '-', icon = NULL, revision = $3, updated_at = now(), deleted_at = now()
WHERE user_id = $1 AND id = $2;

-- name: CategoryHasChildren :one
SELECT EXISTS (
  SELECT 1 FROM categories c
  WHERE c.user_id = sqlc.arg(user_id) AND c.deleted_at IS NULL
    AND c.parent_id = sqlc.arg(id)::text
);

-- name: CategoryInUse :one
SELECT (
  EXISTS (SELECT 1 FROM transactions t
    WHERE t.user_id = sqlc.arg(user_id) AND t.deleted_at IS NULL AND t.category_id = sqlc.arg(id)::text)
  OR EXISTS (SELECT 1 FROM recurring_items r
    WHERE r.user_id = sqlc.arg(user_id) AND r.deleted_at IS NULL AND r.category_id = sqlc.arg(id)::text)
  OR EXISTS (SELECT 1 FROM budgets b
    WHERE b.user_id = sqlc.arg(user_id) AND b.deleted_at IS NULL AND b.category_id = sqlc.arg(id)::text)
)::boolean;
