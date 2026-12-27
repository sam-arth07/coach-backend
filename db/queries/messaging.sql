-- name: ListThreadsAsCoach :many
-- The name is that of the other person.
SELECT t.id, t.coach_user_id, t.coachee_user_id, t.last_message_preview, t.last_message_at,
       t.unread_by_coach, t.unread_by_coachee, t.created_at,
       (SELECT m.sent_at FROM messages m WHERE m.thread_id = t.id ORDER BY m.seq DESC LIMIT 1)::timestamptz AS newest_sent_at,
       COALESCE(cp.name, '') AS coach_name,
       COALESCE(cop.name, '') AS coachee_name,
       cp.photo_ref AS coach_photo_ref, cop.photo_ref AS coachee_photo_ref,
       (coach.deleted_at IS NOT NULL OR coachee.deleted_at IS NOT NULL)::boolean AS account_deleted
FROM threads t
JOIN users coach ON coach.id = t.coach_user_id
JOIN users coachee ON coachee.id = t.coachee_user_id
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.coach_user_id = sqlc.arg('coach_user_id')
  AND strpos(lower(COALESCE(cop.name, '')), lower(sqlc.arg('name_part')::text)) > 0
ORDER BY t.last_message_at DESC, t.id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountThreadsAsCoach :one
SELECT count(*)
FROM threads t
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.coach_user_id = sqlc.arg('coach_user_id')
  AND strpos(lower(COALESCE(cop.name, '')), lower(sqlc.arg('name_part')::text)) > 0;

-- name: ListThreadsAsCoachee :many
SELECT t.id, t.coach_user_id, t.coachee_user_id, t.last_message_preview, t.last_message_at,
       t.unread_by_coach, t.unread_by_coachee, t.created_at,
       (SELECT m.sent_at FROM messages m WHERE m.thread_id = t.id ORDER BY m.seq DESC LIMIT 1)::timestamptz AS newest_sent_at,
       COALESCE(cp.name, '') AS coach_name,
       COALESCE(cop.name, '') AS coachee_name,
       cp.photo_ref AS coach_photo_ref, cop.photo_ref AS coachee_photo_ref,
       (coach.deleted_at IS NOT NULL OR coachee.deleted_at IS NOT NULL)::boolean AS account_deleted
FROM threads t
JOIN users coach ON coach.id = t.coach_user_id
JOIN users coachee ON coachee.id = t.coachee_user_id
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.coachee_user_id = sqlc.arg('coachee_user_id')
  AND strpos(lower(COALESCE(cp.name, '')), lower(sqlc.arg('name_part')::text)) > 0
ORDER BY t.last_message_at DESC, t.id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountThreadsAsCoachee :one
SELECT count(*)
FROM threads t
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
WHERE t.coachee_user_id = sqlc.arg('coachee_user_id')
  AND strpos(lower(COALESCE(cp.name, '')), lower(sqlc.arg('name_part')::text)) > 0;

-- name: GetThreadByID :one
SELECT * FROM threads WHERE id = $1;

-- name: GetThreadWithNamesByID :one
SELECT t.id, t.coach_user_id, t.coachee_user_id, t.last_message_preview, t.last_message_at,
       t.unread_by_coach, t.unread_by_coachee, t.created_at,
       (SELECT m.sent_at FROM messages m WHERE m.thread_id = t.id ORDER BY m.seq DESC LIMIT 1)::timestamptz AS newest_sent_at,
       COALESCE(cp.name, '') AS coach_name,
       COALESCE(cop.name, '') AS coachee_name,
       cp.photo_ref AS coach_photo_ref, cop.photo_ref AS coachee_photo_ref,
       (coach.deleted_at IS NOT NULL OR coachee.deleted_at IS NOT NULL)::boolean AS account_deleted
FROM threads t
JOIN users coach ON coach.id = t.coach_user_id
JOIN users coachee ON coachee.id = t.coachee_user_id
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

-- name: MarkThreadMessaged :exec
-- Run this before InsertMessage in the same transaction. It locks the thread
-- row, so messages in one thread commit in seq order. Without that, a reader
-- could see seq 5, move its cursor past it, and never be given a late seq 4.
--
-- Only the other side becomes unread. The sender's own flag stays as it was:
-- a message may have arrived that they haven't been shown yet.
UPDATE threads
SET last_message_preview = sqlc.arg('preview'),
    last_message_at = now(),
    unread_by_coach = unread_by_coach OR NOT sqlc.arg('sender_is_coach')::boolean,
    unread_by_coachee = unread_by_coachee OR sqlc.arg('sender_is_coach')::boolean
WHERE id = sqlc.arg('id');

-- name: MarkThreadReadByCoach :exec
-- Open chats call this every few seconds, so it writes only on a change.
UPDATE threads SET unread_by_coach = false WHERE id = $1 AND unread_by_coach;

-- name: MarkThreadReadByCoachee :exec
UPDATE threads SET unread_by_coachee = false WHERE id = $1 AND unread_by_coachee;

-- name: ListMessagesByThread :many
SELECT * FROM messages WHERE thread_id = $1 ORDER BY seq;

-- name: ListMessagesAfter :many
SELECT * FROM messages WHERE thread_id = $1 AND seq > $2 ORDER BY seq;

-- name: GetMessageSeq :one
SELECT seq FROM messages WHERE thread_id = $1 AND id = $2;

-- name: InsertMessage :one
-- clock_timestamp(), not now(): the transaction may have waited for the lock.
-- No row comes back for a request_id this sender already used in the thread.
INSERT INTO messages (thread_id, sender_is_coach, text, request_id, photo_key, suggested_starts_at, withdrawn_starts_at, sent_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, clock_timestamp())
ON CONFLICT (thread_id, sender_is_coach, request_id) DO NOTHING
RETURNING *;

-- name: RemoveMessagePhotosOfUser :exec
UPDATE messages m SET photo_key = NULL
FROM threads t
WHERE t.id = m.thread_id AND m.photo_key IS NOT NULL
  AND ((m.sender_is_coach AND t.coach_user_id = sqlc.arg('user_id'))
    OR (NOT m.sender_is_coach AND t.coachee_user_id = sqlc.arg('user_id')));

-- name: GetMessageByRequestID :one
SELECT * FROM messages WHERE thread_id = $1 AND sender_is_coach = $2 AND request_id = $3;

-- name: HasCoachReply :one
SELECT EXISTS(SELECT 1 FROM messages WHERE thread_id = $1 AND sender_is_coach = true) AS has_reply;

-- name: CoachProfileExistsForThread :one
SELECT EXISTS(SELECT 1 FROM coach_profiles WHERE user_id = $1) AS coach_exists;

-- name: CoachAcceptsNewThreads :one
SELECT availability_set FROM coach_profiles WHERE user_id = $1;

-- name: GetCoachThreadStats :one
-- The coach home's numbers in one read. A thread counts as replied once the
-- coach has sent anything in it. One that can't be answered because the learner
-- deleted their account isn't answerable. The same rules as ComputeCoachReplyRates.
SELECT count(*) AS total,
       count(*) FILTER (WHERE t.unread_by_coach) AS unread,
       count(*) FILTER (WHERE r.replied) AS replied,
       count(*) FILTER (WHERE r.replied OR coachee.deleted_at IS NULL) AS answerable
FROM threads t
JOIN users coachee ON coachee.id = t.coachee_user_id
CROSS JOIN LATERAL (
    SELECT EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = t.id AND m.sender_is_coach) AS replied
) r
WHERE t.coach_user_id = $1;

-- name: LockUsersForMessage :many
-- Whether the accounts of these two people were deleted. Holds the rows, so that
-- neither can be while the message, or the booking it belongs to, is written.
-- Run it before anything that locks the conversation.
SELECT (deleted_at IS NOT NULL)::boolean AS is_deleted FROM users
WHERE id IN (sqlc.arg('coach_user_id'), sqlc.arg('coachee_user_id'))
ORDER BY id FOR KEY SHARE;
