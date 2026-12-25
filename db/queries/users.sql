-- name: CreateUser :exec
INSERT INTO users (id) VALUES ($1)
ON CONFLICT (id) DO NOTHING;

-- name: GetUser :one
SELECT
  u.id,
  u.revision,
  u.main_currency,
  u.deletion_requested_at,
  (SELECT count(*) FROM transactions t WHERE t.user_id = u.id AND t.deleted_at IS NULL) AS transaction_count
FROM users u
WHERE u.id = $1;

-- name: UpdateMainCurrency :execrows
UPDATE users SET main_currency = $2
WHERE id = $1 AND deletion_requested_at IS NULL;
