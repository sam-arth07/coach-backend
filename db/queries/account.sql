-- name: LockDeletions :exec
-- One deletion at a time. Two people who share a session would otherwise cancel
-- it for each other, and one of them would be refused.
SELECT pg_advisory_xact_lock(hashtext('account_deletion'));

-- name: LockUserForDeletion :one
-- Waits for messages and bookings that are being written for this person, which
-- hold the row FOR KEY SHARE, and makes later ones wait and then see deleted_at.
SELECT clerk_user_id FROM users WHERE id = $1 FOR UPDATE;

-- name: InsertAccountDeletion :exec
INSERT INTO account_deletions (user_id, clerk_user_id) VALUES ($1, $2) ON CONFLICT (user_id) DO NOTHING;

-- name: ListAccountDeletions :many
SELECT * FROM account_deletions WHERE requested_at < sqlc.arg('before') ORDER BY requested_at LIMIT 100;

-- name: DeleteAccountDeletion :exec
DELETE FROM account_deletions WHERE user_id = $1;
