-- name: ListThreadsAsCoach :many
SELECT t.id, t.coach_user_id, t.coachee_user_id, t.last_message_preview, t.last_message_at,
       t.unread_by_coach, t.unread_by_coachee, t.created_at,
       COALESCE(cp.name, '') AS coach_name,
       COALESCE(cop.name, '') AS coachee_name
FROM threads t
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.coach_user_id = $1
ORDER BY t.last_message_at DESC
LIMIT $2 OFFSET $3;

-- name: CountThreadsAsCoach :one
SELECT count(*) FROM threads WHERE coach_user_id = $1;

-- name: ListThreadsAsCoachee :many
SELECT t.id, t.coach_user_id, t.coachee_user_id, t.last_message_preview, t.last_message_at,
       t.unread_by_coach, t.unread_by_coachee, t.created_at,
       COALESCE(cp.name, '') AS coach_name,
       COALESCE(cop.name, '') AS coachee_name
FROM threads t
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.coachee_user_id = $1
ORDER BY t.last_message_at DESC
LIMIT $2 OFFSET $3;

-- name: CountThreadsAsCoachee :one
SELECT count(*) FROM threads WHERE coachee_user_id = $1;

-- name: GetThreadByID :one
SELECT * FROM threads WHERE id = $1;

-- name: GetThreadWithNamesByID :one
SELECT t.id, t.coach_user_id, t.coachee_user_id, t.last_message_preview, t.last_message_at,
       t.unread_by_coach, t.unread_by_coachee, t.created_at,
       COALESCE(cp.name, '') AS coach_name,
       COALESCE(cop.name, '') AS coachee_name
FROM threads t
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.id = $1;

-- name: GetThreadIDByCoachAndCoachee :one
SELECT id FROM threads WHERE coach_user_id = $1 AND coachee_user_id = $2;

-- name: InsertThreadIfNotExists :one
INSERT INTO threads (coach_user_id, coachee_user_id)
VALUES ($1, $2)
ON CONFLICT (coach_user_id, coachee_user_id) DO NOTHING
RETURNING id;

-- name: UpdateThreadAfterMessage :exec
UPDATE threads
SET last_message_preview = $2,
    last_message_at = now(),
    unread_by_coach = $3,
    unread_by_coachee = $4
WHERE id = $1;

-- name: UpdateThreadAfterOutreach :exec
-- For a coachee message sent from outside the open conversation (send
-- interest, POST /threads). Unlike UpdateThreadAfterMessage it leaves
-- unread_by_coachee alone: they may still have a coach reply they haven't seen.
UPDATE threads
SET last_message_preview = $2,
    last_message_at = now(),
    unread_by_coach = true
WHERE id = $1;

-- name: MarkThreadReadByCoach :exec
UPDATE threads SET unread_by_coach = false WHERE id = $1;

-- name: MarkThreadReadByCoachee :exec
UPDATE threads SET unread_by_coachee = false WHERE id = $1;

-- name: ListMessagesByThread :many
SELECT * FROM messages WHERE thread_id = $1 ORDER BY sent_at ASC;

-- name: InsertMessage :one
INSERT INTO messages (thread_id, sender_is_coach, text)
VALUES ($1, $2, $3)
RETURNING *;

-- name: HasCoachReply :one
SELECT EXISTS(SELECT 1 FROM messages WHERE thread_id = $1 AND sender_is_coach = true) AS has_reply;

-- name: CoachProfileExistsForThread :one
SELECT EXISTS(SELECT 1 FROM coach_profiles WHERE user_id = $1) AS coach_exists;
