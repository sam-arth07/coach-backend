-- Batch-job-written only (see internal/jobs) — never computed inline in a
-- request handler. See guide §9.
CREATE TABLE responsiveness_stats (
    coach_user_id       UUID PRIMARY KEY REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    reply_rate_percent  INT NOT NULL DEFAULT 0,
    responsive_tier     TEXT NOT NULL DEFAULT 'STANDARD' CHECK (responsive_tier IN ('STANDARD', 'RESPONSIVE')),
    computed_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
