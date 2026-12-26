-- name: GetLearner :one
-- The learner of a conversation as its coach sees them. No row for anyone else.
SELECT t.coachee_user_id, COALESCE(n.text, '')::text AS note,
       (u.deleted_at IS NOT NULL)::boolean AS account_deleted,
       COUNT(b.id) AS sessions_done, MAX(b.starts_at)::timestamptz AS last_session_at
FROM threads t
JOIN users u ON u.id = t.coachee_user_id
LEFT JOIN learner_notes n ON n.coach_user_id = t.coach_user_id AND n.coachee_user_id = t.coachee_user_id
LEFT JOIN bookings b ON b.coach_user_id = t.coach_user_id AND b.coachee_user_id = t.coachee_user_id
    AND b.status = 'CONFIRMED' AND b.ends_at <= now()
WHERE t.id = sqlc.arg('thread_id') AND t.coach_user_id = sqlc.arg('coach_user_id')
GROUP BY t.id, u.id, n.text;

-- name: SaveLearnerNote :exec
INSERT INTO learner_notes (coach_user_id, coachee_user_id, text)
VALUES ($1, $2, $3)
ON CONFLICT (coach_user_id, coachee_user_id) DO UPDATE SET text = EXCLUDED.text, updated_at = now();

-- name: DeleteLearnerNote :exec
DELETE FROM learner_notes WHERE coach_user_id = $1 AND coachee_user_id = $2;

-- name: DeleteLearnerNotesOfUser :exec
DELETE FROM learner_notes WHERE coach_user_id = sqlc.arg('user_id') OR coachee_user_id = sqlc.arg('user_id');
