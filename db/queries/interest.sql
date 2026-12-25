-- name: GetCoachProfileUserID :one
-- Existence check only (does the coachId reference a real coach_profiles
-- row) — internal/interest does not own coach_profiles, it only reads it.
-- See CLAUDE.md "Ownership boundary example".
SELECT user_id FROM coach_profiles WHERE user_id = $1;

-- name: CreateInterest :one
-- No row comes back for a request_id the coachee already used with this coach.
INSERT INTO interests (coach_user_id, coachee_user_id, service_name, message, consent_given, request_id)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (coachee_user_id, coach_user_id, request_id) DO NOTHING
RETURNING *;

-- name: GetInterestByRequestID :one
SELECT * FROM interests WHERE coachee_user_id = $1 AND coach_user_id = $2 AND request_id = $3;

-- name: DeleteInterestsForCoach :exec
DELETE FROM interests WHERE coach_user_id = $1;

-- name: EraseInterestMessages :exec
-- The rows stay, because the number of people interested in a coach is counted from them.
UPDATE interests SET message = '' WHERE coachee_user_id = $1;
