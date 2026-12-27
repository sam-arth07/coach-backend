-- name: GetLearner :one
-- The learner of a conversation as its coach sees them. No row for anyone else.
SELECT t.coachee_user_id, COALESCE(n.text, '')::text AS note, COALESCE(cop.goal, '')::text AS goal,
       (u.deleted_at IS NOT NULL)::boolean AS account_deleted,
       COUNT(b.id) AS sessions_done, MAX(b.starts_at)::timestamptz AS last_session_at,
       (SELECT count(*) FROM practice_tasks p WHERE p.thread_id = t.id AND p.done_at IS NULL) AS tasks_to_do,
       (SELECT count(*) FROM practice_tasks p WHERE p.thread_id = t.id
           AND p.done_at > COALESCE(MAX(b.starts_at), '-infinity')) AS tasks_done,
       COALESCE((SELECT ps.sessions FROM prepaid_sessions ps WHERE ps.coach_user_id = t.coach_user_id AND ps.coachee_user_id = t.coachee_user_id), 0)::int AS prepaid_sessions
FROM threads t
JOIN users u ON u.id = t.coachee_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
LEFT JOIN learner_notes n ON n.coach_user_id = t.coach_user_id AND n.coachee_user_id = t.coachee_user_id
LEFT JOIN bookings b ON b.coach_user_id = t.coach_user_id AND b.coachee_user_id = t.coachee_user_id
    AND b.status = 'CONFIRMED' AND b.ends_at <= now()
WHERE t.id = sqlc.arg('thread_id') AND t.coach_user_id = sqlc.arg('coach_user_id')
GROUP BY t.id, u.id, n.text, cop.goal;

-- name: SaveLearnerNote :exec
INSERT INTO learner_notes (coach_user_id, coachee_user_id, text)
VALUES ($1, $2, $3)
ON CONFLICT (coach_user_id, coachee_user_id) DO UPDATE SET text = EXCLUDED.text, updated_at = now();

-- name: DeleteLearnerNote :exec
DELETE FROM learner_notes WHERE coach_user_id = $1 AND coachee_user_id = $2;

-- name: DeleteLearnerNotesOfUser :exec
DELETE FROM learner_notes WHERE coach_user_id = sqlc.arg('user_id') OR coachee_user_id = sqlc.arg('user_id');

-- name: ListLearners :many
-- Everyone who booked this coach or paid for sessions, or whom the coach has a note about. Whoever
-- comes next is first, then those without a session ahead, last seen first.
SELECT t.id AS thread_id, COALESCE(cop.name, '')::text AS name, cop.photo_ref,
       (u.deleted_at IS NOT NULL)::boolean AS account_deleted, COALESCE(n.text, '')::text AS note, COALESCE(cop.goal, '')::text AS goal,
       s.sessions_done, s.unpaid_sessions, s.last_session_at, s.next_session_at,
       p.tasks_to_do, p.tasks_done,
       COALESCE((SELECT ps.sessions FROM prepaid_sessions ps WHERE ps.coach_user_id = t.coach_user_id AND ps.coachee_user_id = t.coachee_user_id), 0)::int AS prepaid_sessions
FROM threads t
JOIN users u ON u.id = t.coachee_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
LEFT JOIN learner_notes n ON n.coach_user_id = t.coach_user_id AND n.coachee_user_id = t.coachee_user_id
CROSS JOIN LATERAL (
    SELECT count(*) AS sessions,
           count(*) FILTER (WHERE b.ends_at <= now()) AS sessions_done,
           count(*) FILTER (WHERE b.ends_at <= now() AND b.paid_at IS NULL) AS unpaid_sessions,
           (max(b.starts_at) FILTER (WHERE b.ends_at <= now()))::timestamptz AS last_session_at,
           (min(b.starts_at) FILTER (WHERE b.ends_at > now()))::timestamptz AS next_session_at
    FROM bookings b
    WHERE b.coach_user_id = t.coach_user_id AND b.coachee_user_id = t.coachee_user_id AND b.status = 'CONFIRMED'
) s
CROSS JOIN LATERAL (
    SELECT count(*) FILTER (WHERE pt.done_at IS NULL) AS tasks_to_do,
           count(*) FILTER (WHERE pt.done_at > COALESCE(s.last_session_at, '-infinity')) AS tasks_done
    FROM practice_tasks pt WHERE pt.thread_id = t.id
) p
WHERE t.coach_user_id = sqlc.arg('coach_user_id') AND (s.sessions > 0 OR n.text IS NOT NULL OR EXISTS (SELECT 1 FROM prepaid_sessions pre WHERE pre.coach_user_id = t.coach_user_id
       AND pre.coachee_user_id = t.coachee_user_id AND pre.sessions > 0))
  AND strpos(lower(COALESCE(cop.name, '')), lower(sqlc.arg('name_part')::text)) > 0
ORDER BY s.next_session_at NULLS LAST, s.last_session_at DESC NULLS LAST, t.id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountLearners :one
-- How many ListLearners has on all pages.
SELECT count(*)
FROM threads t
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.coach_user_id = sqlc.arg('coach_user_id')
  AND strpos(lower(COALESCE(cop.name, '')), lower(sqlc.arg('name_part')::text)) > 0
  AND (EXISTS (SELECT 1 FROM bookings b WHERE b.coach_user_id = t.coach_user_id
               AND b.coachee_user_id = t.coachee_user_id AND b.status = 'CONFIRMED')
       OR EXISTS (SELECT 1 FROM learner_notes n WHERE n.coach_user_id = t.coach_user_id
                  AND n.coachee_user_id = t.coachee_user_id)
       OR EXISTS (SELECT 1 FROM prepaid_sessions pre WHERE pre.coach_user_id = t.coach_user_id
                  AND pre.coachee_user_id = t.coachee_user_id AND pre.sessions > 0));
