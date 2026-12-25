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
    -- A PENDING booking whose start has passed was never answered. It reads as
    -- EXPIRED, without a job that has to write that down.
    status              TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'CONFIRMED', 'DECLINED', 'CANCELLED')),
    cancelled_by_coach  BOOLEAN,
    request_id          UUID,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (starts_at < ends_at),
    -- The database, not a check in the code, is what stops two learners from
    -- getting the same time. Back-to-back sessions don't overlap.
    CONSTRAINT bookings_no_overlap EXCLUDE USING gist (
        coach_user_id WITH =,
        tstzrange(starts_at, ends_at) WITH &&
    ) WHERE (status IN ('PENDING', 'CONFIRMED'))
);
CREATE INDEX idx_bookings_coach ON bookings (coach_user_id, starts_at);
CREATE INDEX idx_bookings_coachee ON bookings (coachee_user_id, starts_at);
CREATE UNIQUE INDEX uq_bookings_request ON bookings (coachee_user_id, request_id);

-- A booking with everything either side is shown about it, and the only place
-- that says what expired and upcoming mean.
CREATE VIEW booking_details AS
SELECT b.id, b.coach_user_id, b.coachee_user_id, b.starts_at, b.ends_at, b.delivery_mode, b.price, b.note,
       b.cancelled_by_coach,
       (CASE WHEN b.status = 'PENDING' AND b.starts_at <= now() THEN 'EXPIRED' ELSE b.status END)::text AS status,
       ((b.status = 'CONFIRMED' AND b.ends_at > now()) OR (b.status = 'PENDING' AND b.starts_at > now()))::boolean AS upcoming,
       cp.name AS coach_name, cp.photo_ref AS coach_photo_ref, COALESCE(cp.location, '')::text AS coach_location,
       COALESCE(cop.name, '')::text AS coachee_name, cop.photo_ref AS coachee_photo_ref,
       t.id AS thread_id
FROM bookings b
JOIN coach_profiles cp ON cp.user_id = b.coach_user_id
JOIN threads t ON t.coach_user_id = b.coach_user_id AND t.coachee_user_id = b.coachee_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = b.coachee_user_id;
