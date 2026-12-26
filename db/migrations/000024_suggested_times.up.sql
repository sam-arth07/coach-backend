-- The time of a session that a coach proposes in a message, for the learner to book.
ALTER TABLE messages ADD COLUMN suggested_starts_at TIMESTAMPTZ;
