-- name: UpdateCoachVerificationStatus :one
UPDATE coach_profiles
SET verification_status = $2, updated_at = now()
WHERE user_id = $1
RETURNING *;
