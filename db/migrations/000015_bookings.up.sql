-- Lets the exclusion constraint below compare coach_user_id with "=" in a GiST index.
CREATE EXTENSION IF NOT EXISTS btree_gist;

-- When a coach can be booked. Weekly hours are wall-clock times in the coach's
-- own zone, so 7:00 stays 7:00 when that zone changes its clocks.
CREATE TABLE booking_settings (
    coach_user_id   UUID PRIMARY KEY REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    time_zone       TEXT NOT NULL,                      -- IANA name, e.g. Asia/Kolkata
    session_minutes INT NOT NULL CHECK (session_minutes IN (30, 45, 60, 90)),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE booking_hours (
    coach_user_id   UUID NOT NULL REFERENCES booking_settings(coach_user_id) ON DELETE CASCADE,
    day_of_week     TEXT NOT NULL CHECK (day_of_week IN ('MONDAY','TUESDAY','WEDNESDAY','THURSDAY','FRIDAY','SATURDAY','SUNDAY')),
    start_minute    INT NOT NULL CHECK (start_minute >= 0),
    end_minute      INT NOT NULL CHECK (end_minute <= 1440),
    PRIMARY KEY (coach_user_id, day_of_week, start_minute),
    CHECK (start_minute < end_minute)
);

CREATE TABLE bookings (
    id                  UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coach_user_id       UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    coachee_user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    starts_at           TIMESTAMPTZ NOT NULL,
    ends_at             TIMESTAMPTZ NOT NULL,
    delivery_mode       TEXT NOT NULL CHECK (delivery_mode IN ('REMOTE', 'IN_PERSON')),
    price               INT NOT NULL,                   -- what was agreed, whatever the coach charges later
    note                TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL DEFAULT 'CONFIRMED' CHECK (status IN ('CONFIRMED', 'CANCELLED')),
    cancelled_by_coach  BOOLEAN,                        -- NULL unless cancelled
    request_id          UUID,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (starts_at < ends_at),
    -- The database, not a check in the code, is what stops two learners from
    -- getting the same time. Back-to-back sessions don't overlap.
    CONSTRAINT bookings_no_overlap EXCLUDE USING gist (
        coach_user_id WITH =,
        tstzrange(starts_at, ends_at) WITH &&
    ) WHERE (status = 'CONFIRMED')
);
CREATE INDEX idx_bookings_coach ON bookings (coach_user_id, starts_at);
CREATE INDEX idx_bookings_coachee ON bookings (coachee_user_id, starts_at);
CREATE UNIQUE INDEX uq_bookings_request ON bookings (coachee_user_id, request_id);

-- A booking with everything either side is shown about it, and the only place
-- that says what upcoming means.
CREATE VIEW booking_details AS
SELECT b.id, b.coach_user_id, b.coachee_user_id, b.starts_at, b.ends_at, b.delivery_mode, b.price, b.note,
       b.status, b.cancelled_by_coach, (b.status = 'CONFIRMED' AND b.ends_at > now())::boolean AS upcoming,
       cp.name AS coach_name, cp.photo_ref AS coach_photo_ref, COALESCE(cp.location, '')::text AS coach_location,
       COALESCE(cop.name, '')::text AS coachee_name, cop.photo_ref AS coachee_photo_ref,
       t.id AS thread_id
FROM bookings b
JOIN coach_profiles cp ON cp.user_id = b.coach_user_id
JOIN threads t ON t.coach_user_id = b.coach_user_id AND t.coachee_user_id = b.coachee_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = b.coachee_user_id;

-- Messages the app writes itself, like "Session booked". Nobody has to answer
-- them, and they are not an answer either.
ALTER TABLE messages ADD COLUMN automatic BOOLEAN NOT NULL DEFAULT false;

-- What a coach's reply rate is made of, for the coach's own numbers and for the
-- ranking: of the conversations in which the learner wrote something, those in
-- which the coach did too.
CREATE VIEW thread_replies AS
SELECT t.id AS thread_id, t.coach_user_id, t.unread_by_coach,
       EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = t.id AND NOT m.sender_is_coach AND NOT m.automatic) AS asked,
       EXISTS (SELECT 1 FROM messages m WHERE m.thread_id = t.id AND m.sender_is_coach AND NOT m.automatic) AS replied
FROM threads t;
