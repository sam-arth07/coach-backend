-- name: ComputeCoachReplyRates :many
-- One row per coach that has at least one thread: total distinct threads,
-- and how many of those threads contain at least one coach-sent message.
-- A thread whose learner deleted their account before the coach answered is
-- left out, because nobody can answer it any more.
-- Coaches with zero such threads simply don't appear here (see internal/jobs,
-- which skips writing a responsiveness_stats row for them entirely).
SELECT
    t.coach_user_id AS coach_user_id,
    COUNT(DISTINCT t.id) AS total_threads,
    COUNT(DISTINCT t.id) FILTER (
        WHERE EXISTS (
            SELECT 1 FROM messages m
            WHERE m.thread_id = t.id AND m.sender_is_coach = true
        )
    ) AS replied_threads
FROM threads t
JOIN users coachee ON coachee.id = t.coachee_user_id
WHERE coachee.deleted_at IS NULL
   OR EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = t.id AND m.sender_is_coach)
GROUP BY t.coach_user_id;

-- name: DeleteResponsivenessStats :exec
-- Run before writing the new ones, so a coach who has none any more loses the old.
DELETE FROM responsiveness_stats;

-- name: UpsertResponsivenessStat :exec
INSERT INTO responsiveness_stats (coach_user_id, reply_rate_percent, responsive_tier, computed_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (coach_user_id) DO UPDATE
SET reply_rate_percent = EXCLUDED.reply_rate_percent,
    responsive_tier = EXCLUDED.responsive_tier,
    computed_at = now();
