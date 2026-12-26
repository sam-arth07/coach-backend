-- name: GetPracticeThread :one
-- The conversation that tasks belong to, with the names of both sides.
SELECT t.id, t.coach_user_id, t.coachee_user_id, cp.name AS coach_name, COALESCE(cop.name, '')::text AS coachee_name,
       (coach.deleted_at IS NOT NULL OR coachee.deleted_at IS NOT NULL)::boolean AS account_deleted
FROM threads t
JOIN users coach ON coach.id = t.coach_user_id
JOIN users coachee ON coachee.id = t.coachee_user_id
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = t.coachee_user_id
WHERE t.id = $1;

-- name: LockPracticeThread :exec
-- Makes changes to the tasks of one conversation wait for each other, so that
-- each sees what the one before did.
SELECT 1 FROM threads WHERE id = $1 FOR UPDATE;

-- name: ListPracticeTasks :many
-- What is left to do first, in the order it was given, then what was done last.
SELECT * FROM practice_tasks
WHERE thread_id = sqlc.arg('thread_id')
ORDER BY (done_at IS NOT NULL), done_at DESC, created_at, id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountPracticeTasks :one
SELECT count(*) AS total, count(*) FILTER (WHERE done_at IS NULL) AS open,
       count(*) FILTER (WHERE created_at > now() - interval '10 minutes') AS just_added
FROM practice_tasks WHERE thread_id = $1;

-- name: ListOpenPracticeTasksOfLearner :many
-- Across all their coaches, the longest waiting first.
SELECT p.*, cp.name AS coach_name
FROM practice_tasks p
JOIN threads t ON t.id = p.thread_id
JOIN coach_profiles cp ON cp.user_id = t.coach_user_id
WHERE t.coachee_user_id = sqlc.arg('coachee_user_id') AND p.done_at IS NULL
ORDER BY p.created_at, p.id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountOpenPracticeTasksOfLearner :one
SELECT count(*) FROM practice_tasks p JOIN threads t ON t.id = p.thread_id
WHERE t.coachee_user_id = $1 AND p.done_at IS NULL;

-- name: GetPracticeTask :one
SELECT * FROM practice_tasks WHERE id = $1;

-- name: GetPracticeTaskByRequest :one
SELECT * FROM practice_tasks WHERE thread_id = $1 AND request_id = $2;

-- name: InsertPracticeTask :one
INSERT INTO practice_tasks (thread_id, text, request_id) VALUES ($1, $2, $3) RETURNING *;

-- name: DeletePracticeTask :exec
DELETE FROM practice_tasks WHERE id = $1;

-- name: SetPracticeTaskDone :one
-- Ticking off a task again keeps the time of the first tick.
UPDATE practice_tasks SET done_at = CASE WHEN sqlc.arg('done')::boolean THEN COALESCE(done_at, now()) END
WHERE id = sqlc.arg('id')
RETURNING *;

-- name: MarkDonePracticeTold :execrows
-- How many tasks the coach hasn't heard about yet.
UPDATE practice_tasks SET coach_told_at = now()
WHERE thread_id = $1 AND done_at IS NOT NULL AND coach_told_at IS NULL;

-- name: DeletePracticeTasksOfUser :exec
DELETE FROM practice_tasks p USING threads t
WHERE t.id = p.thread_id AND (t.coach_user_id = sqlc.arg('user_id') OR t.coachee_user_id = sqlc.arg('user_id'));
