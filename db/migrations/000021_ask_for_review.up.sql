-- When the learner was asked to rate the coach after this session. NULL if not.
ALTER TABLE bookings ADD COLUMN review_asked_at TIMESTAMPTZ;

CREATE INDEX idx_bookings_to_review ON bookings (ends_at) WHERE status = 'CONFIRMED' AND review_asked_at IS NULL;
