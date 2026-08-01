-- Backs both the Coach (marketplace read model) and CoachProfile (edit-oriented)
-- client DTOs from a single source of truth. See guide §3.
CREATE TABLE coach_profiles (
    user_id             UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    name                TEXT NOT NULL DEFAULT '',
    photo_ref           TEXT,
    bio                 TEXT NOT NULL DEFAULT '',
    subcategory         TEXT,
    delivery_mode       TEXT CHECK (delivery_mode IN ('REMOTE', 'IN_PERSON', 'BOTH')),
    price_per_session   INT,
    experience_years    INT,
    location            TEXT,
    availability_set    BOOLEAN NOT NULL DEFAULT false,
    audience_types      TEXT[] NOT NULL DEFAULT '{}',   -- ADULTS | KIDS
    batch_types         TEXT[] NOT NULL DEFAULT '{}',   -- ONE_ON_ONE | GROUP | ONLINE
    verification_status TEXT NOT NULL DEFAULT 'NONE' CHECK (verification_status IN ('NONE', 'PENDING', 'VERIFIED')),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE coach_categories (
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    category_id     TEXT NOT NULL REFERENCES categories(id),
    PRIMARY KEY (coach_user_id, category_id)
);

CREATE TABLE coaches_media (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    media_ref       TEXT NOT NULL,
    position        INT NOT NULL DEFAULT 0
);
CREATE INDEX idx_coaches_media_coach ON coaches_media(coach_user_id, position);

CREATE TABLE certifications (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    issuer          TEXT NOT NULL,
    proof_ref       TEXT
);
CREATE INDEX idx_certifications_coach ON certifications(coach_user_id);

CREATE TABLE session_packages (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    hourly_price    INT NOT NULL,
    monthly_price   INT NOT NULL,
    note            TEXT
);
CREATE INDEX idx_session_packages_coach ON session_packages(coach_user_id);

CREATE TABLE session_days (
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    day_of_week     TEXT NOT NULL CHECK (day_of_week IN ('MONDAY','TUESDAY','WEDNESDAY','THURSDAY','FRIDAY','SATURDAY','SUNDAY')),
    PRIMARY KEY (coach_user_id, day_of_week)
);
