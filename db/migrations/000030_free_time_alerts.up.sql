-- Learners who want to know when a coach who is fully booked has a free time.
-- The row goes once they have been told.
CREATE TABLE free_time_alerts (
    coachee_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (coachee_user_id, coach_user_id)
);
CREATE INDEX free_time_alerts_coach_idx ON free_time_alerts (coach_user_id);
