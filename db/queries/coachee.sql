-- name: GetCoacheeProfile :one
SELECT * FROM coachee_profiles WHERE user_id = $1;

-- name: UpsertCoacheeProfile :one
INSERT INTO coachee_profiles (user_id, name, photo_ref, location)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id) DO UPDATE SET
    name = EXCLUDED.name,
    photo_ref = EXCLUDED.photo_ref,
    location = EXCLUDED.location,
    updated_at = now()
RETURNING *;

-- name: EraseCoacheeProfile :exec
-- The row stays: conversations, sessions and reviews show its name.
-- It is created for someone who never saved a profile, for the same reason.
INSERT INTO coachee_profiles (user_id, name) VALUES ($1, 'Deleted account')
ON CONFLICT (user_id) DO UPDATE
SET name = EXCLUDED.name, photo_ref = NULL, location = '', updated_at = now();
