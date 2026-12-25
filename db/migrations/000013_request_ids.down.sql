DROP INDEX uq_interests_request;
ALTER TABLE interests DROP COLUMN request_id;

DROP INDEX uq_messages_request;
ALTER TABLE messages DROP COLUMN request_id;
