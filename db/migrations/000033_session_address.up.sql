-- Where a coach's sessions in person take place, such as "12 MG Road, 2nd floor".
-- Their public profile only has the area.
ALTER TABLE booking_settings ADD COLUMN address TEXT NOT NULL DEFAULT '';

-- As in migration 29, plus address, only while there is a session to go to.
CREATE OR REPLACE VIEW booking_details AS
SELECT b.id, b.coach_user_id, b.coachee_user_id, b.starts_at, b.ends_at, b.delivery_mode, b.price, b.note,
       b.status, b.cancelled_by_coach, (b.status = 'CONFIRMED' AND b.ends_at > now())::boolean AS upcoming,
       cp.name AS coach_name, cp.photo_ref AS coach_photo_ref, COALESCE(cp.location, '')::text AS coach_location,
       COALESCE(cop.name, '')::text AS coachee_name, cop.photo_ref AS coachee_photo_ref,
       t.id AS thread_id,
       (coach.deleted_at IS NOT NULL OR coachee.deleted_at IS NOT NULL)::boolean AS account_deleted,
       (CASE WHEN b.delivery_mode = 'REMOTE' AND b.status = 'CONFIRMED' AND b.ends_at > now()
             THEN COALESCE(bs.meeting_link, '') ELSE '' END)::text AS meeting_link,
       (b.paid_at IS NOT NULL)::boolean AS paid,
       b.summary,
       (CASE WHEN b.delivery_mode = 'IN_PERSON' AND b.status = 'CONFIRMED' AND b.ends_at > now()
             THEN COALESCE(bs.address, '') ELSE '' END)::text AS address
FROM bookings b
JOIN users coach ON coach.id = b.coach_user_id
JOIN users coachee ON coachee.id = b.coachee_user_id
JOIN coach_profiles cp ON cp.user_id = b.coach_user_id
JOIN threads t ON t.coach_user_id = b.coach_user_id AND t.coachee_user_id = b.coachee_user_id
LEFT JOIN coachee_profiles cop ON cop.user_id = b.coachee_user_id
LEFT JOIN booking_settings bs ON bs.coach_user_id = b.coach_user_id;
