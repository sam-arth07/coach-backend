-- Coaches a learner keeps to compare or come back to.
CREATE TABLE saved_coaches (
    coachee_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (coachee_user_id, coach_user_id)
);
CREATE INDEX saved_coaches_coach_idx ON saved_coaches (coach_user_id);
