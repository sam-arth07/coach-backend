DROP INDEX idx_threads_coach_recent;
DROP INDEX idx_threads_coachee_recent;
CREATE INDEX idx_messages_thread ON messages (thread_id, sent_at);
DROP INDEX idx_messages_thread_seq;
ALTER TABLE messages DROP COLUMN seq;
