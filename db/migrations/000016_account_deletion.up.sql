-- A deleted account keeps its users row, without anything that identifies the
-- person, so the people they talked to keep their own side of the conversation.
ALTER TABLE users ADD COLUMN deleted_at TIMESTAMPTZ;

-- Deletions that still have work left outside this database: the sign-in at
-- Clerk and the photos in storage. A row goes away once both are done.
CREATE TABLE account_deletions (
    user_id         UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    clerk_user_id   TEXT NOT NULL UNIQUE,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- As in migration 15, plus account_deleted.
CREATE OR REPLACE VIEW booking_details AS
SELECT b.id, b.coach_user_id, b.coachee_user_id, b.starts_at, b.ends_at, b.delivery_mode, b.price, b.note,
       b.status, b.cancelled_by_coach, (b.status = 'CONFIRMED' AND b.ends_at > now())::boolean AS upcoming,
       cp.name AS coach_name, cp.photo_ref AS coach_photo_ref, COALESCE(cp.location, '')::text AS coach_location,
       COALESCE(cop.name, '')::text AS coachee_name, cop.photo_ref AS coachee_photo_ref,
       t.id AS thread_id,
       (coach.deleted_at IS NOT NULL OR coachee.deleted_at IS NOT NULL)::boolean AS account_deleted
FROM bookings b
JOIN users coach ON coach.id = b.coach_user_id
JOIN users coachee ON coachee.id = b.coachee_user_id
JOIN coach_profiles cp ON cp.user_id = b.coach_user_id
JOIN threads t ON t.coach_user_id = b.coach_user_id AND t.coachee_user_id = b.coachee_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = b.coachee_user_id;
