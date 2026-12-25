-- The app sends its own id with each message and interest and repeats it when
-- it retries, for example after losing the response. These indexes make the
-- second attempt a no-op. Rows without an id (older apps) never conflict,
-- because NULLs are distinct in a unique index.
ALTER TABLE messages ADD COLUMN request_id UUID;
CREATE UNIQUE INDEX uq_messages_request ON messages (thread_id, sender_is_coach, request_id);

ALTER TABLE interests ADD COLUMN request_id UUID;
CREATE UNIQUE INDEX uq_interests_request ON interests (coachee_user_id, coach_user_id, request_id);
