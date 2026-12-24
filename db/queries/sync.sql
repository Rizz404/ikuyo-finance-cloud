-- name: GetSyncEpoch :one
SELECT id FROM sync_epoch;

-- name: LockUser :one
-- NO KEY UPDATE: antrean push tanpa menahan insert yang merujuk ke users.
SELECT revision, deletion_requested_at FROM users
WHERE id = $1
FOR NO KEY UPDATE;

-- name: SetUserRevision :exec
UPDATE users SET revision = $2 WHERE id = $1;

-- name: GetAppliedMutation :one
SELECT request_hash, revision FROM applied_mutations
WHERE user_id = $1 AND mutation_id = $2;

-- name: InsertAppliedMutation :exec
INSERT INTO applied_mutations (user_id, mutation_id, request_hash, revision)
VALUES ($1, $2, $3, $4);
