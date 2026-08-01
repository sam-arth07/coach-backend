-- name: GetCoachProfileUserID :one
-- Existence check only (does the coachId reference a real coach_profiles
-- row) — internal/interest does not own coach_profiles, it only reads it.
-- See CLAUDE.md "Ownership boundary example".
SELECT user_id FROM coach_profiles WHERE user_id = $1;

-- name: CreateInterest :one
INSERT INTO interests (coach_user_id, coachee_user_id, service_name, message, consent_given)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;
