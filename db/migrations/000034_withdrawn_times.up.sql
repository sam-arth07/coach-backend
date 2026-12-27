-- The time of an earlier suggestion that the coach takes back with this message.
ALTER TABLE messages ADD COLUMN withdrawn_starts_at TIMESTAMPTZ;
