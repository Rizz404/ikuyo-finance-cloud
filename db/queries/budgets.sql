-- name: GetBudget :one
SELECT * FROM budgets
WHERE user_id = $1 AND id = $2;

-- name: ListBudgetChanges :many
SELECT * FROM budgets
WHERE user_id = sqlc.arg(user_id) AND revision > sqlc.arg(after)
ORDER BY revision
LIMIT sqlc.arg(max_rows);

-- name: UpsertBudget :exec
INSERT INTO budgets (user_id, id, category_id, currency, amount_minor, period, start_on, end_on, revision, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (user_id, id) DO UPDATE SET
  category_id  = excluded.category_id,
  currency     = excluded.currency,
  amount_minor = excluded.amount_minor,
  period       = excluded.period,
  start_on     = excluded.start_on,
  end_on       = excluded.end_on,
  revision     = excluded.revision,
  created_at   = excluded.created_at,
  updated_at   = now(),
  deleted_at   = NULL;

-- name: DeleteBudget :exec
UPDATE budgets
SET revision = $3, updated_at = now(), deleted_at = now()
WHERE user_id = $1 AND id = $2;
