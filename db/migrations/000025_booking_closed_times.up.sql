-- Single stretches during which a coach can't be booked, whatever their weekly
-- hours say. With an end, because the length of their sessions can change.
CREATE TABLE booking_closed_times (
    coach_user_id   UUID NOT NULL REFERENCES booking_settings(coach_user_id) ON DELETE CASCADE,
    starts_at       TIMESTAMPTZ NOT NULL,
    ends_at         TIMESTAMPTZ NOT NULL CHECK (ends_at > starts_at),
    PRIMARY KEY (coach_user_id, starts_at)
);
