-- One review per coachee per coach. Rows with a NULL coachee_user_id (deleted
-- accounts, seed data) are distinct to a unique index, so they are unaffected.
--
-- Earlier versions let a coachee review the same coach repeatedly. Only the
-- newest of those stays live; the rest move to reviews_superseded rather than
-- being deleted, so this migration loses nothing and can be reversed.
CREATE TABLE reviews_superseded (
    id              UUID PRIMARY KEY,
    coach_user_id   UUID NOT NULL REFERENCES coach_profiles(user_id) ON DELETE CASCADE,
    coachee_user_id UUID REFERENCES users(id) ON DELETE SET NULL,
    coachee_name    TEXT NOT NULL,
    rating          INT NOT NULL,
    comment         TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL
);

WITH ranked AS (
    SELECT id, row_number() OVER (
        PARTITION BY coach_user_id, coachee_user_id
        ORDER BY created_at DESC, id DESC
    ) AS position
    FROM reviews
    WHERE coachee_user_id IS NOT NULL
), moved AS (
    DELETE FROM reviews USING ranked
    WHERE reviews.id = ranked.id AND ranked.position > 1
    RETURNING reviews.id, reviews.coach_user_id, reviews.coachee_user_id,
              reviews.coachee_name, reviews.rating, reviews.comment, reviews.created_at
)
INSERT INTO reviews_superseded (id, coach_user_id, coachee_user_id, coachee_name, rating, comment, created_at)
SELECT id, coach_user_id, coachee_user_id, coachee_name, rating, comment, created_at FROM moved;

CREATE UNIQUE INDEX uq_reviews_coach_coachee ON reviews(coach_user_id, coachee_user_id);
