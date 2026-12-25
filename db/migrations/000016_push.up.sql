-- Tables of the push package (see push/README.md). user_id is text without a
-- foreign key so the package can move to another app as it is.

-- One row per app installation, owned by whoever is signed in on it.
CREATE TABLE push_devices (
    id            TEXT PRIMARY KEY, -- Firebase installation id
    user_id       TEXT NOT NULL,
    registered_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX push_devices_user_idx ON push_devices (user_id);

-- Notifications still to be sent, one row per device. Rows go away once sent.
CREATE TABLE push_deliveries (
    id              BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    device_id       TEXT NOT NULL REFERENCES push_devices (id) ON DELETE CASCADE,
    user_id         TEXT NOT NULL,
    collapse_key    TEXT NOT NULL DEFAULT '',
    message         JSONB NOT NULL,
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at      TIMESTAMPTZ NOT NULL
);
CREATE INDEX push_deliveries_due_idx ON push_deliveries (next_attempt_at);
CREATE INDEX push_deliveries_device_idx ON push_deliveries (device_id);
