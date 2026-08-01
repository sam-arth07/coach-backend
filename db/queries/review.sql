-- name: CoachProfileExists :one
SELECT EXISTS(SELECT 1 FROM coach_profiles WHERE user_id = $1) AS coach_exists;

-- name: CreateReview :one
INSERT INTO reviews (coach_user_id, coachee_user_id, coachee_name, rating, comment)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: ListReviewsByCoach :many
SELECT * FROM reviews
WHERE coach_user_id = $1
ORDER BY created_at DESC
LIMIT $2 OFFSET $3;

-- name: CountReviewsByCoach :one
SELECT COUNT(*) FROM reviews WHERE coach_user_id = $1;
