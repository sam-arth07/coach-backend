-- When both sides were reminded of a session. NULL until then.
ALTER TABLE bookings ADD COLUMN reminded_at TIMESTAMPTZ;

CREATE INDEX idx_bookings_to_remind ON bookings (starts_at) WHERE status = 'CONFIRMED' AND reminded_at IS NULL;
