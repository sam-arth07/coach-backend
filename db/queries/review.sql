-- name: CoachProfileExists :one
-- A deleted account keeps its row, but can't be reviewed any more.
SELECT EXISTS(
    SELECT 1 FROM coach_profiles cp JOIN users u ON u.id = cp.user_id
    WHERE cp.user_id = $1 AND u.deleted_at IS NULL
) AS coach_exists;

-- name: HasThreadWithCoach :one
-- Read-only look at internal/messaging's table: a conversation is what makes
-- a coachee eligible to review a coach.
SELECT EXISTS(
    SELECT 1 FROM threads WHERE coach_user_id = $1 AND coachee_user_id = $2
) AS has_thread;

-- name: UpsertReview :one
-- One review per coachee per coach: submitting again edits the existing one.
-- coachee_name is a snapshot of the profile name, used only once the account
-- behind the review is gone (reads prefer the live name, see below).
-- "created" is true only when this call inserted the row (xmax is 0 on a
-- freshly inserted tuple, non-zero on one rewritten by DO UPDATE).
INSERT INTO reviews (coach_user_id, coachee_user_id, coachee_name, rating, comment)
VALUES (
    sqlc.arg('coach_user_id'),
    sqlc.arg('coachee_user_id'),
    COALESCE(
        (SELECT NULLIF(btrim(cop.name), '') FROM coachee_profiles cop WHERE cop.user_id = sqlc.arg('coachee_user_id')),
        'Learner'
    ),
    sqlc.arg('rating'),
    sqlc.arg('comment')
)
ON CONFLICT (coach_user_id, coachee_user_id) DO UPDATE
SET coachee_name = EXCLUDED.coachee_name,
    rating = EXCLUDED.rating,
    comment = EXCLUDED.comment,
    -- The coach's answer was to what it said before.
    reply = CASE WHEN reviews.rating = EXCLUDED.rating AND reviews.comment = EXCLUDED.comment THEN reviews.reply END
RETURNING id, coach_user_id, coachee_name, rating, comment, reply, created_at, (xmax = 0)::boolean AS created;

-- name: GetReviewByCoachee :one
SELECT r.id, r.coach_user_id, r.rating, r.comment, r.reply, r.created_at,
       COALESCE(NULLIF(btrim(cop.name), ''), r.coachee_name)::text AS coachee_name
FROM reviews r
LEFT JOIN coachee_profiles cop ON cop.user_id = r.coachee_user_id
WHERE r.coach_user_id = $1 AND r.coachee_user_id = $2;

-- name: ListReviewsByCoach :many
SELECT r.id, r.coach_user_id, r.rating, r.comment, r.reply, r.created_at,
       COALESCE(NULLIF(btrim(cop.name), ''), r.coachee_name)::text AS coachee_name
FROM reviews r
LEFT JOIN coachee_profiles cop ON cop.user_id = r.coachee_user_id
WHERE r.coach_user_id = $1
ORDER BY r.created_at DESC
LIMIT $2 OFFSET $3;

-- name: SetReviewReply :one
-- Saves nothing, and unchanged is false, if the review no longer says what the coach read.
WITH own AS (
    SELECT o.id, (o.rating = sqlc.arg('rating') AND o.comment = sqlc.arg('comment'))::bool AS unchanged,
           o.reply IS NOT NULL AS had_reply, o.coachee_user_id, cp.name AS coach_name
    FROM reviews o
    JOIN coach_profiles cp ON cp.user_id = o.coach_user_id
    WHERE o.id = sqlc.arg('id') AND o.coach_user_id = sqlc.arg('coach_user_id')
    FOR UPDATE OF o
), saved AS (
    UPDATE reviews r SET reply = sqlc.narg('reply') FROM own WHERE r.id = own.id AND own.unchanged
)
SELECT own.unchanged, own.had_reply::bool AS had_reply, own.coachee_user_id, own.coach_name FROM own;

-- name: CountReviewsByCoach :one
SELECT COUNT(*) FROM reviews WHERE coach_user_id = $1;

-- name: DeleteReviewsOfCoach :exec
WITH superseded AS (
    DELETE FROM reviews_superseded s WHERE s.coach_user_id = $1
)
DELETE FROM reviews r WHERE r.coach_user_id = $1;

-- name: EraseReviewerName :exec
WITH superseded AS (
    UPDATE reviews_superseded s SET coachee_name = 'Deleted account' WHERE s.coachee_user_id = $1
)
UPDATE reviews r SET coachee_name = 'Deleted account' WHERE r.coachee_user_id = $1;
