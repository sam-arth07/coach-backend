-- A deleted account keeps its users row, without anything that identifies the
-- person, so the people they talked to keep their own side of the conversation.
ALTER TABLE users ADD COLUMN deleted_at TIMESTAMPTZ;

-- Deletions that still have work left outside this database: the sign-in at
-- Clerk and the photos in storage. A row goes away once both are done.
CREATE TABLE account_deletions (
    user_id         UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    clerk_user_id   TEXT NOT NULL UNIQUE,
    requested_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
