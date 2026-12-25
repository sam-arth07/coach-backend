-- name: ComputeCoachReplyRates :many
-- One row per coach that a learner has written to: in how many conversations,
-- and in how many of those the coach answered. Other coaches don't appear here
-- (see internal/jobs, which skips writing a responsiveness_stats row for them).
SELECT coach_user_id, count(*) AS total_threads, count(*) FILTER (WHERE replied) AS replied_threads
FROM thread_replies
WHERE asked
GROUP BY coach_user_id;

-- name: UpsertResponsivenessStat :exec
INSERT INTO responsiveness_stats (coach_user_id, reply_rate_percent, responsive_tier, computed_at)
VALUES ($1, $2, $3, now())
ON CONFLICT (coach_user_id) DO UPDATE
SET reply_rate_percent = EXCLUDED.reply_rate_percent,
    responsive_tier = EXCLUDED.responsive_tier,
    computed_at = now();
