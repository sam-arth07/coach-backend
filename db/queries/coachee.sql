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
