DROP VIEW booking_details;
DROP TABLE account_deletions;
ALTER TABLE users DROP COLUMN deleted_at;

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
