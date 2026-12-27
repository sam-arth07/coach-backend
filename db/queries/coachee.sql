-- name: GetCoacheeProfile :one
SELECT * FROM coachee_profiles WHERE user_id = $1;

-- name: UpsertCoacheeProfile :one
-- Without a goal the one there is stays.
INSERT INTO coachee_profiles (user_id, name, photo_ref, location, goal)
VALUES ($1, $2, $3, $4, COALESCE(sqlc.narg('goal')::text, ''))
ON CONFLICT (user_id) DO UPDATE SET
    name = EXCLUDED.name,
    photo_ref = EXCLUDED.photo_ref,
    location = EXCLUDED.location,
    goal = COALESCE(sqlc.narg('goal')::text, coachee_profiles.goal),
    updated_at = now()
RETURNING *;

-- name: StartCoacheeProfile :exec
-- Someone who coaches already has given their name and photo. "Coach" is what
-- the app calls a coach who hasn't.
INSERT INTO coachee_profiles (user_id, name, photo_ref)
SELECT cp.user_id, cp.name, cp.photo_ref FROM coach_profiles cp
WHERE cp.user_id = $1 AND btrim(cp.name) NOT IN ('', 'Coach')
ON CONFLICT (user_id) DO NOTHING;

-- name: EraseCoacheeProfile :exec
-- The row stays: conversations, sessions and reviews show its name.
-- It is created for someone who never saved a profile, for the same reason.
INSERT INTO coachee_profiles (user_id, name) VALUES ($1, 'Deleted account')
ON CONFLICT (user_id) DO UPDATE
SET name = EXCLUDED.name, photo_ref = NULL, location = '', goal = '', updated_at = now();
