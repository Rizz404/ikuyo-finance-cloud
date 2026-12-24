-- name: GetRecurringGroup :one
SELECT * FROM recurring_groups
WHERE user_id = $1 AND id = $2;

-- name: ListRecurringGroupChanges :many
SELECT * FROM recurring_groups
WHERE user_id = sqlc.arg(user_id) AND revision > sqlc.arg(after)
ORDER BY revision
LIMIT sqlc.arg(max_rows);

-- name: UpsertRecurringGroup :exec
INSERT INTO recurring_groups (
  user_id, id, name, description, is_active, is_paused, pause_start_at, pause_end_at,
  frequency, schedule_time, day_of_week, day_of_month, month_of_year, interval_days,
  active_days_mask, start_on, end_on, effective_from, revision, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20)
ON CONFLICT (user_id, id) DO UPDATE SET
  name             = excluded.name,
  description      = excluded.description,
  is_active        = excluded.is_active,
  is_paused        = excluded.is_paused,
  pause_start_at   = excluded.pause_start_at,
  pause_end_at     = excluded.pause_end_at,
  frequency        = excluded.frequency,
  schedule_time    = excluded.schedule_time,
  day_of_week      = excluded.day_of_week,
  day_of_month     = excluded.day_of_month,
  month_of_year    = excluded.month_of_year,
  interval_days    = excluded.interval_days,
  active_days_mask = excluded.active_days_mask,
  start_on         = excluded.start_on,
  end_on           = excluded.end_on,
  effective_from   = excluded.effective_from,
  revision         = excluded.revision,
  created_at       = excluded.created_at,
  updated_at       = now(),
  deleted_at       = NULL;

-- name: DeleteRecurringGroup :exec
UPDATE recurring_groups
SET name = '-', description = NULL, revision = $3, updated_at = now(), deleted_at = now()
WHERE user_id = $1 AND id = $2;

-- name: RecurringGroupHasItems :one
-- Termasuk item yang is_active-nya false; hanya yang sudah dihapus yang diabaikan.
SELECT EXISTS (
  SELECT 1 FROM recurring_items r
  WHERE r.user_id = sqlc.arg(user_id) AND r.deleted_at IS NULL
    AND r.group_id = sqlc.arg(id)::text
);

-- name: GetRecurringItem :one
SELECT * FROM recurring_items
WHERE user_id = $1 AND id = $2;

-- name: ListRecurringItemChanges :many
SELECT * FROM recurring_items
WHERE user_id = sqlc.arg(user_id) AND revision > sqlc.arg(after)
ORDER BY revision
LIMIT sqlc.arg(max_rows);

-- name: UpsertRecurringItem :exec
INSERT INTO recurring_items (
  user_id, id, group_id, asset_id, category_id, kind, amount_minor, description,
  is_active, sort_order, revision, created_at
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (user_id, id) DO UPDATE SET
  group_id     = excluded.group_id,
  asset_id     = excluded.asset_id,
  category_id  = excluded.category_id,
  kind         = excluded.kind,
  amount_minor = excluded.amount_minor,
  description  = excluded.description,
  is_active    = excluded.is_active,
  sort_order   = excluded.sort_order,
  revision     = excluded.revision,
  created_at   = excluded.created_at,
  updated_at   = now(),
  deleted_at   = NULL;

-- name: DeleteRecurringItem :exec
UPDATE recurring_items
SET description = NULL, revision = $3, updated_at = now(), deleted_at = now()
WHERE user_id = $1 AND id = $2;
