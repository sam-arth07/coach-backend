-- name: GetBookingSettings :one
SELECT * FROM booking_settings WHERE coach_user_id = $1;

-- name: ListBookingHours :many
SELECT * FROM booking_hours WHERE coach_user_id = $1 ORDER BY day_of_week, start_minute;

-- name: UpsertBookingSettings :exec
-- Without a meeting_link or an address the one there is stays.
INSERT INTO booking_settings (coach_user_id, time_zone, session_minutes, meeting_link, address)
VALUES (sqlc.arg('coach_user_id'), sqlc.arg('time_zone'), sqlc.arg('session_minutes'), COALESCE(sqlc.narg('meeting_link')::text, ''),
        COALESCE(sqlc.narg('address')::text, ''))
ON CONFLICT (coach_user_id) DO UPDATE
SET time_zone = EXCLUDED.time_zone, session_minutes = EXCLUDED.session_minutes,
    meeting_link = COALESCE(sqlc.narg('meeting_link')::text, booking_settings.meeting_link),
    address = COALESCE(sqlc.narg('address')::text, booking_settings.address), updated_at = now();

-- name: DeleteBookingHours :exec
DELETE FROM booking_hours WHERE coach_user_id = $1;

-- name: InsertBookingHours :exec
INSERT INTO booking_hours (coach_user_id, day_of_week, start_minute, end_minute) VALUES ($1, $2, $3, $4);

-- name: ListDaysOff :many
SELECT to_char(day, 'YYYY-MM-DD')::text AS day FROM booking_days_off WHERE coach_user_id = $1 ORDER BY day;

-- name: DeleteDaysOff :exec
DELETE FROM booking_days_off WHERE coach_user_id = $1;

-- name: InsertDaysOff :exec
INSERT INTO booking_days_off (coach_user_id, day)
SELECT sqlc.arg('coach_user_id')::uuid, d::date FROM unnest(sqlc.arg('days')::text[]) AS d;

-- name: GetBookableCoach :one
-- What a booking needs to know about the coach. internal/coach owns the table.
SELECT delivery_mode, price_per_session FROM coach_profiles WHERE user_id = $1;

-- name: ListTakenTimes :many
SELECT starts_at, ends_at FROM bookings
WHERE coach_user_id = $1 AND status = 'CONFIRMED' AND ends_at > sqlc.arg('from_time') AND starts_at < sqlc.arg('to_time');

-- name: ListClosedTimes :many
SELECT starts_at, ends_at FROM booking_closed_times WHERE coach_user_id = $1 AND ends_at > sqlc.arg('from_time');

-- name: CloseTime :exec
INSERT INTO booking_closed_times (coach_user_id, starts_at, ends_at) VALUES ($1, $2, $3)
ON CONFLICT (coach_user_id, starts_at) DO UPDATE SET ends_at = greatest(booking_closed_times.ends_at, EXCLUDED.ends_at);

-- name: OpenTime :exec
-- Whatever overlaps it, which can be more than one after the length of sessions changed.
DELETE FROM booking_closed_times
WHERE coach_user_id = $1 AND starts_at < sqlc.arg('to_time') AND ends_at > sqlc.arg('from_time');

-- name: DeletePastClosedTimes :exec
DELETE FROM booking_closed_times WHERE coach_user_id = $1 AND ends_at < now();

-- name: ListSuggestedTimes :many
-- What the coach suggested to this learner in their chat, unless it is booked, or they took it back or cancelled a session at that time since.
-- internal/messaging owns the tables.
SELECT DISTINCT m.suggested_starts_at::timestamptz AS starts_at
FROM threads t JOIN messages m ON m.thread_id = t.id
WHERE t.coach_user_id = $1 AND t.coachee_user_id = $2 AND m.sender_is_coach AND m.suggested_starts_at > sqlc.arg('from_time')::timestamptz
  AND NOT EXISTS (SELECT 1 FROM bookings b
                  WHERE b.coach_user_id = t.coach_user_id AND b.coachee_user_id = t.coachee_user_id
                    AND b.starts_at = m.suggested_starts_at
                    AND (b.status = 'CONFIRMED' OR (b.cancelled_by_coach AND b.updated_at > m.sent_at)))
  AND NOT EXISTS (SELECT 1 FROM messages w
                  WHERE w.thread_id = m.thread_id AND w.withdrawn_starts_at = m.suggested_starts_at AND w.seq > m.seq)
ORDER BY starts_at;

-- name: GetBookingIDByRequestID :one
SELECT id FROM bookings WHERE coachee_user_id = $1 AND request_id = $2;

-- name: LockBookingCalendar :exec
-- Bookings of one coach go in one at a time. Two that overlap would otherwise
-- wait for each other in the exclusion constraint, which ends in a deadlock error.
SELECT 1 FROM booking_settings WHERE coach_user_id = $1 FOR UPDATE;

-- name: CountUpcomingBookings :one
SELECT count(*) FROM bookings
WHERE coach_user_id = $1 AND coachee_user_id = $2 AND status = 'CONFIRMED' AND starts_at > now();

-- name: InsertBooking :one
INSERT INTO bookings (coach_user_id, coachee_user_id, starts_at, ends_at, delivery_mode, price, note, request_id, prepaid, paid_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, sqlc.arg('prepaid')::boolean, CASE WHEN sqlc.arg('prepaid')::boolean THEN now() END)
RETURNING id;

-- name: CancelBooking :one
-- No row when it was cancelled already or the session has started. A prepaid one
-- isn't paid any more, because the learner can book another for it.
UPDATE bookings
SET status = 'CANCELLED', cancelled_by_coach = sqlc.arg('by_coach')::boolean, updated_at = now(),
    paid_at = CASE WHEN NOT prepaid THEN paid_at END
WHERE id = sqlc.arg('id') AND status = 'CONFIRMED' AND starts_at > now()
RETURNING prepaid;

-- name: GetPrepaidSessions :one
-- How many a coach's learner has left, by their conversation.
SELECT t.coachee_user_id, COALESCE(p.sessions, 0)::int AS sessions, (u.deleted_at IS NOT NULL)::boolean AS account_deleted
FROM threads t
JOIN users u ON u.id = t.coachee_user_id
LEFT JOIN prepaid_sessions p ON p.coach_user_id = t.coach_user_id AND p.coachee_user_id = t.coachee_user_id
WHERE t.id = sqlc.arg('thread_id') AND t.coach_user_id = sqlc.arg('coach_user_id');

-- name: SetPrepaidSessions :exec
INSERT INTO prepaid_sessions (coach_user_id, coachee_user_id, sessions) VALUES ($1, $2, $3)
ON CONFLICT (coach_user_id, coachee_user_id) DO UPDATE SET sessions = EXCLUDED.sessions;

-- name: TakePrepaidSession :one
-- How many are left then. No row if there was none.
UPDATE prepaid_sessions SET sessions = sessions - 1
WHERE coach_user_id = $1 AND coachee_user_id = $2 AND sessions > 0
RETURNING sessions;

-- name: ReturnPrepaidSession :exec
INSERT INTO prepaid_sessions (coach_user_id, coachee_user_id, sessions) VALUES ($1, $2, 1)
ON CONFLICT (coach_user_id, coachee_user_id) DO UPDATE SET sessions = prepaid_sessions.sessions + 1;

-- name: ListPrepaidSessions :many
-- What a learner has left with each coach.
SELECT p.coach_user_id, cp.name AS coach_name, p.sessions
FROM prepaid_sessions p
JOIN coach_profiles cp ON cp.user_id = p.coach_user_id
WHERE p.coachee_user_id = $1 AND p.sessions > 0
ORDER BY cp.name, p.coach_user_id;

-- name: DeletePrepaidSessionsOf :exec
DELETE FROM prepaid_sessions WHERE coach_user_id = sqlc.arg('user_id') OR coachee_user_id = sqlc.arg('user_id');

-- name: MoveBooking :execrows
-- Changes nothing when the session has started, or was cancelled or moved meanwhile.
UPDATE bookings
SET starts_at = sqlc.arg('starts_at'), ends_at = sqlc.arg('ends_at'), reminded_at = NULL, updated_at = now()
WHERE id = sqlc.arg('id') AND status = 'CONFIRMED' AND starts_at > now() AND starts_at = sqlc.arg('moved_from');

-- name: GetBooking :one
SELECT * FROM booking_details WHERE id = $1;

-- name: ListBookingsAsCoach :many
-- Upcoming ones soonest first, past ones latest first.
SELECT * FROM booking_details
WHERE coach_user_id = $1 AND upcoming = sqlc.arg('upcoming')::boolean
ORDER BY CASE WHEN sqlc.arg('upcoming')::boolean THEN starts_at END, starts_at DESC, id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountBookingsAsCoach :one
SELECT count(*) FROM booking_details WHERE coach_user_id = $1 AND upcoming = sqlc.arg('upcoming')::boolean;

-- name: ListBookingsAsCoachee :many
SELECT * FROM booking_details
WHERE coachee_user_id = $1 AND upcoming = sqlc.arg('upcoming')::boolean
ORDER BY CASE WHEN sqlc.arg('upcoming')::boolean THEN starts_at END, starts_at DESC, id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountBookingsAsCoachee :one
SELECT count(*) FROM booking_details WHERE coachee_user_id = $1 AND upcoming = sqlc.arg('upcoming')::boolean;

-- name: ListCancellableBookings :many
-- In the order their conversations are locked in, so two accounts deleted at the
-- same moment can't wait for each other.
SELECT * FROM booking_details
WHERE (coach_user_id = sqlc.arg('user_id') OR coachee_user_id = sqlc.arg('user_id'))
  AND status = 'CONFIRMED' AND starts_at > now()
ORDER BY thread_id, starts_at;

-- name: DeleteBookingSettings :exec
DELETE FROM booking_settings WHERE coach_user_id = $1;

-- name: MarkReminded :many
-- Sessions that start within the notice and weren't reminded of yet. Whoever
-- booked or moved one shortly before it starts still remembers it.
UPDATE bookings SET reminded_at = now()
WHERE status = 'CONFIRMED' AND reminded_at IS NULL
  AND starts_at > now() AND starts_at <= now() + sqlc.arg('notice')::interval
  AND updated_at < starts_at - 2 * sqlc.arg('notice')::interval
RETURNING id;

-- name: MarkReviewAsked :many
-- Sessions that ended a short while ago. A learner is asked about each coach
-- once, and not at all if they rated them already.
UPDATE bookings b SET review_asked_at = now()
WHERE b.status = 'CONFIRMED' AND b.review_asked_at IS NULL
  AND b.ends_at <= now() AND b.ends_at > now() - sqlc.arg('within')::interval
  AND NOT EXISTS (SELECT 1 FROM reviews r
                  WHERE r.coach_user_id = b.coach_user_id AND r.coachee_user_id = b.coachee_user_id)
  AND NOT EXISTS (SELECT 1 FROM bookings earlier
                  WHERE earlier.coach_user_id = b.coach_user_id AND earlier.coachee_user_id = b.coachee_user_id
                    AND earlier.review_asked_at IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM users u
                  WHERE u.id IN (b.coach_user_id, b.coachee_user_id) AND u.deleted_at IS NOT NULL)
RETURNING b.id;

-- name: ListBookableCoaches :many
-- Coaches in the lists who can be booked, for the next free time of each.
SELECT bs.coach_user_id, bs.time_zone, bs.session_minutes
FROM booking_settings bs JOIN coach_profiles cp ON cp.user_id = bs.coach_user_id
WHERE cp.availability_set AND cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL;

-- name: ListAllBookingHours :many
SELECT * FROM booking_hours;

-- name: ListAllDaysOff :many
SELECT coach_user_id, to_char(day, 'YYYY-MM-DD')::text AS day FROM booking_days_off WHERE day >= current_date - 1;

-- name: ListAllBusyTimes :many
-- Sessions and closed times of every coach.
SELECT b.coach_user_id, b.starts_at, b.ends_at FROM bookings b
WHERE b.status = 'CONFIRMED' AND b.ends_at > sqlc.arg('from_time') AND b.starts_at < sqlc.arg('to_time')
UNION ALL
SELECT c.coach_user_id, c.starts_at, c.ends_at FROM booking_closed_times c
WHERE c.ends_at > sqlc.arg('from_time') AND c.starts_at < sqlc.arg('to_time');

-- name: SetBookingPaid :execrows
-- Repeating it keeps the time it was first noted. Leaves updated_at alone, which
-- MarkReminded takes for the learner's last change. A cancelled session
-- can't become paid, but the note can be taken back once the money was returned.
-- One that isn't paid isn't prepaid either, so cancelling it gives nothing back.
UPDATE bookings
SET paid_at = CASE WHEN sqlc.arg('paid')::boolean THEN COALESCE(paid_at, now()) END,
    prepaid = prepaid AND sqlc.arg('paid')::boolean
WHERE id = sqlc.arg('id') AND (status = 'CONFIRMED' OR NOT sqlc.arg('paid')::boolean);

-- name: SetBookingNote :one
-- Only for a session that is still ahead. is_changed is false when it said the
-- same before. Leaves updated_at alone, like SetBookingPaid.
WITH before AS (
    SELECT o.id, o.note FROM bookings o
    WHERE o.id = sqlc.arg('id') AND o.status = 'CONFIRMED' AND o.starts_at > now()
    FOR UPDATE
)
UPDATE bookings b SET note = sqlc.arg('note')
FROM before WHERE b.id = before.id
RETURNING (before.note <> sqlc.arg('note'))::boolean AS is_changed;

-- name: SetBookingSummary :one
-- Only for a session that has started. is_first is false when it had a summary
-- already. Leaves updated_at alone, like SetBookingPaid.
WITH before AS (
    SELECT o.id, o.summary FROM bookings o
    WHERE o.id = sqlc.arg('id') AND o.status = 'CONFIRMED' AND o.starts_at <= now()
    FOR UPDATE
)
UPDATE bookings b SET summary = sqlc.arg('summary')
FROM before WHERE b.id = before.id
RETURNING (before.summary = '')::boolean AS is_first;

-- name: ListEarlierSummaries :many
-- The summaries of the pair's sessions before this one, latest first.
SELECT e.id, e.starts_at, e.summary
FROM bookings b
JOIN bookings e ON e.coach_user_id = b.coach_user_id AND e.coachee_user_id = b.coachee_user_id
WHERE b.id = sqlc.arg('booking_id') AND e.starts_at < b.starts_at AND e.status = 'CONFIRMED' AND e.summary <> ''
ORDER BY e.starts_at DESC
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountEarlierSummaries :one
SELECT count(*)
FROM bookings b
JOIN bookings e ON e.coach_user_id = b.coach_user_id AND e.coachee_user_id = b.coachee_user_id
WHERE b.id = sqlc.arg('booking_id') AND e.starts_at < b.starts_at AND e.status = 'CONFIRMED' AND e.summary <> '';

-- name: ListUnpaidBookings :many
-- A coach's sessions that took place and weren't noted as paid, latest first.
SELECT * FROM booking_details
WHERE coach_user_id = $1 AND status = 'CONFIRMED' AND NOT upcoming AND NOT paid
ORDER BY starts_at DESC, id
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: GetEarnings :one
-- What a coach's sessions that took place come to: the unpaid ones, and all of
-- those since the month began in their own time zone.
SELECT count(*) FILTER (WHERE NOT b.paid) AS unpaid_sessions,
       COALESCE(sum(b.price) FILTER (WHERE NOT b.paid), 0)::bigint AS unpaid_amount,
       count(*) FILTER (WHERE b.starts_at >= m.start) AS month_sessions,
       COALESCE(sum(b.price) FILTER (WHERE b.starts_at >= m.start), 0)::bigint AS month_amount
FROM booking_details b
CROSS JOIN (
    SELECT date_trunc('month', now(), COALESCE((SELECT s.time_zone FROM booking_settings s WHERE s.coach_user_id = $1), 'UTC')) AS start
) m
WHERE b.coach_user_id = $1 AND b.status = 'CONFIRMED' AND NOT b.upcoming;

-- name: GetProgress :one
-- What someone's sessions that took place come to, on one side of them. Weeks
-- begin on Monday in the time zone they ask for. The weeks in a row go on until
-- a whole week without a session is over.
WITH done AS (
    SELECT starts_at, ends_at, CASE WHEN sqlc.arg('as_coach')::boolean THEN coachee_user_id ELSE coach_user_id END AS other_user_id,
           date_trunc('week', starts_at AT TIME ZONE sqlc.arg('time_zone')::text)::date AS week
    FROM bookings
    WHERE CASE WHEN sqlc.arg('as_coach')::boolean THEN coach_user_id ELSE coachee_user_id END = sqlc.arg('user_id')::uuid
      AND status = 'CONFIRMED' AND ends_at <= now()
), weeks AS (
    -- Weeks that follow each other all get the same last_week.
    SELECT week, (week + 7 * (row_number() OVER (ORDER BY week DESC) - 1)::int) AS last_week
    FROM (SELECT DISTINCT week FROM done) d
), this_week AS (
    SELECT date_trunc('week', now() AT TIME ZONE sqlc.arg('time_zone')::text)::date AS week
)
SELECT (SELECT count(*) FROM done) AS sessions,
       (SELECT COALESCE(sum(extract(epoch FROM ends_at - starts_at)) / 60, 0)::bigint FROM done) AS minutes,
       (SELECT count(DISTINCT other_user_id) FROM done) AS people,
       (SELECT count(*) FROM weeks
        WHERE last_week = (SELECT max(week) FROM weeks) AND last_week >= t.week - 7) AS weeks_in_a_row,
       EXISTS (SELECT 1 FROM weeks WHERE week = t.week) AS had_session_this_week
FROM this_week t;

-- name: AddFreeTimeAlert :exec
-- Asking again starts the time it is kept for from the beginning.
INSERT INTO free_time_alerts (coachee_user_id, coach_user_id) VALUES ($1, $2)
ON CONFLICT (coachee_user_id, coach_user_id) DO UPDATE SET created_at = now();

-- name: DeleteFreeTimeAlert :exec
DELETE FROM free_time_alerts WHERE coachee_user_id = $1 AND coach_user_id = $2;

-- name: HasFreeTimeAlert :one
SELECT EXISTS (SELECT 1 FROM free_time_alerts WHERE coachee_user_id = $1 AND coach_user_id = $2);

-- name: DeleteFreeTimeAlertsOf :exec
-- Both the ones someone asked for and the ones about them.
DELETE FROM free_time_alerts WHERE coachee_user_id = sqlc.arg('user_id') OR coach_user_id = sqlc.arg('user_id');

-- name: DeleteOldFreeTimeAlerts :exec
-- After that long, the learner has found someone else.
DELETE FROM free_time_alerts WHERE created_at < now() - interval '60 days';

-- name: HasFreeTimeAlerts :one
SELECT EXISTS (SELECT 1 FROM free_time_alerts);

-- name: TakeFreeTimeAlerts :many
-- Removes the alerts about these coaches, so nobody is told twice.
WITH taken AS (
    DELETE FROM free_time_alerts WHERE coach_user_id = ANY(sqlc.arg('coach_ids')::uuid[])
    RETURNING coachee_user_id, coach_user_id
)
SELECT t.coachee_user_id, t.coach_user_id, cp.name AS coach_name
FROM taken t JOIN coach_profiles cp ON cp.user_id = t.coach_user_id;
