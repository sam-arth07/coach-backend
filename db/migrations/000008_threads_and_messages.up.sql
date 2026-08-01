CREATE TABLE threads (
    id                      UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coach_user_id           UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    coachee_user_id         UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    last_message_preview    TEXT NOT NULL DEFAULT '',
    last_message_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    unread_by_coach         BOOLEAN NOT NULL DEFAULT true,
    unread_by_coachee       BOOLEAN NOT NULL DEFAULT false,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (coach_user_id, coachee_user_id)
);

CREATE TABLE messages (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    thread_id       UUID NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
    sender_is_coach BOOLEAN NOT NULL,
    text            TEXT NOT NULL,
    sent_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_messages_thread ON messages(thread_id, sent_at);
