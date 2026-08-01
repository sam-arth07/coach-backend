CREATE TABLE interests (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    coachee_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    service_name    TEXT NOT NULL,
    message         TEXT NOT NULL DEFAULT '',
    consent_given   BOOLEAN NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_interests_coach ON interests(coach_user_id, created_at DESC);
