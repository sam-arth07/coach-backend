-- seq is the order of a conversation and the cursor for "what's new since the
-- last message I have" (GET /threads/{id}/messages?after=). sent_at can't be
-- either: two messages may share a timestamp, or commit in the other order.
ALTER TABLE messages ADD COLUMN seq BIGINT;

UPDATE messages m
SET seq = ordered.n
FROM (SELECT id, row_number() OVER (ORDER BY sent_at, id) AS n FROM messages) ordered
WHERE m.id = ordered.id;

ALTER TABLE messages ALTER COLUMN seq SET NOT NULL;
ALTER TABLE messages ALTER COLUMN seq ADD GENERATED ALWAYS AS IDENTITY;
SELECT setval(pg_get_serial_sequence('messages', 'seq'), (SELECT COALESCE(max(seq), 0) + 1 FROM messages), false);

CREATE UNIQUE INDEX idx_messages_thread_seq ON messages (thread_id, seq);
DROP INDEX idx_messages_thread;

-- The inbox is polled while the app is open. The UNIQUE constraint only starts
-- with the coach, so a learner's inbox had to scan every thread.
CREATE INDEX idx_threads_coachee_recent ON threads (coachee_user_id, last_message_at DESC);
CREATE INDEX idx_threads_coach_recent ON threads (coach_user_id, last_message_at DESC);
