-- What a coach gives a learner to practise until the next session.
CREATE TABLE practice_tasks (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    thread_id     UUID NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    text          TEXT NOT NULL,
    -- Made up by the app, so that a retry doesn't add the task twice.
    request_id    UUID NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Null until the learner ticks it off.
    done_at       TIMESTAMPTZ,
    -- When the coach was notified that it is done, so they hear about each task once.
    coach_told_at TIMESTAMPTZ,
    UNIQUE (thread_id, request_id)
);
