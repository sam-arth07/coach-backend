-- What a coach writes down about a learner, for themselves only.
CREATE TABLE learner_notes (
    coach_user_id   UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    coachee_user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    text            TEXT NOT NULL,
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (coach_user_id, coachee_user_id)
);
CREATE INDEX learner_notes_coachee_idx ON learner_notes (coachee_user_id);
