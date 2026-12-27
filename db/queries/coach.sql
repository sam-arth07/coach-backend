-- Coach discovery + coach's own profile (internal/coach). See guide §3, §5.1-5.2.
--
-- Every "core" query below returns the same computed-field shape:
--   is_new            := coach_profiles.created_at > now() - 30 days
--   interested_count  := LEFT JOIN to a pre-aggregated one-row-per-coach
--                        derived table over interests, COALESCE'd to 0.
--   responsive_tier   := LEFT JOIN responsiveness_stats, COALESCE'd to
--                        'STANDARD' when the batch job hasn't written a row
--                        yet (see guide §9 — that job doesn't exist until a
--                        later PR)
-- All of them also gate on "minimally complete" (delivery_mode IS NOT NULL
-- AND price_per_session IS NOT NULL) so an in-progress onboarding profile
-- never surfaces through any discovery endpoint.
--
-- The queries that list coaches also require availability_set: a coach who
-- turned off "accepting new coachees" is told they are hidden. GetCoachByID
-- doesn't, because people who already chat with them still open their page. It
-- returns the flag instead.
--
-- rating/ratingCount are deliberately NOT computed here. sqlc's built-in
-- (non-database) nullability analyzer never marks an AVG()-derived output
-- column as nullable — tried as a correlated scalar subquery, a LEFT JOIN to
-- a derived table, and a CASE/NULL-forcing expression, all three came back
-- as a plain non-pointer float64. Since a `float64` can't hold SQL NULL,
-- that would panic on Scan for the very common case of a coach with zero
-- reviews, and would silently violate the "rating: null means no reviews,
-- never coalesce to 0" rule from guide §3 even if it didn't panic. Instead,
-- raw (coach_user_id, rating) rows come back via ListReviewRatingsByCoachIDs
-- below — same batch-by-ANY($1) shape as the other child collections — and
-- Repository computes avg/count in Go, where nil-vs-zero is an explicit,
-- testable decision instead of an sqlc inference guess.

-- name: GetCategories :many
SELECT id, name FROM categories ORDER BY name;

-- name: ListCoaches :many
SELECT
    cp.user_id, cp.name, cp.photo_ref, cp.bio, cp.subcategory, cp.delivery_mode,
    cp.price_per_session, cp.experience_years, cp.location, cp.audience_types,
    cp.batch_types, cp.verification_status, cp.created_at,
    (cp.created_at > now() - interval '30 days') AS is_new,
    COALESCE(itr.interested_count, 0)::int AS interested_count,
    COALESCE(rs.responsive_tier, 'STANDARD') AS responsive_tier
FROM coach_profiles cp
LEFT JOIN (
    SELECT coach_user_id, COUNT(*) AS interested_count
    FROM interests GROUP BY coach_user_id
) itr ON itr.coach_user_id = cp.user_id
LEFT JOIN responsiveness_stats rs ON rs.coach_user_id = cp.user_id
WHERE cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL
  AND cp.availability_set
  AND (sqlc.narg('category_id')::text IS NULL OR EXISTS (
        SELECT 1 FROM coach_categories cc
        WHERE cc.coach_user_id = cp.user_id AND cc.category_id = sqlc.narg('category_id')
      ))
ORDER BY cp.created_at DESC
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountCoaches :one
SELECT COUNT(*) FROM coach_profiles cp
WHERE cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL
  AND cp.availability_set
  AND (sqlc.narg('category_id')::text IS NULL OR EXISTS (
        SELECT 1 FROM coach_categories cc
        WHERE cc.coach_user_id = cp.user_id AND cc.category_id = sqlc.narg('category_id')
      ));

-- name: ListFeaturedCoaches :many
-- Curated list, no pagination per spec — capped to a sane ceiling so an
-- unbounded editorial list can't blow up the response.
SELECT
    cp.user_id, cp.name, cp.photo_ref, cp.bio, cp.subcategory, cp.delivery_mode,
    cp.price_per_session, cp.experience_years, cp.location, cp.audience_types,
    cp.batch_types, cp.verification_status, cp.created_at,
    (cp.created_at > now() - interval '30 days') AS is_new,
    COALESCE(itr.interested_count, 0)::int AS interested_count,
    COALESCE(rs.responsive_tier, 'STANDARD') AS responsive_tier
FROM coach_profiles cp
LEFT JOIN (
    SELECT coach_user_id, COUNT(*) AS interested_count
    FROM interests GROUP BY coach_user_id
) itr ON itr.coach_user_id = cp.user_id
LEFT JOIN responsiveness_stats rs ON rs.coach_user_id = cp.user_id
WHERE cp.is_featured = true
  AND cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL
  AND cp.availability_set
ORDER BY cp.created_at DESC
LIMIT 20;

-- name: ListCoachesForRanking :many
-- No LIMIT/OFFSET here on purpose: CoachRankingScorer.Score() runs in Go over
-- the full eligible set (photoGallery/packages/certifications/sessionDays
-- aren't scoreable in SQL), then the handler sorts and paginates in memory.
-- Fine at this scale (~1000 users, guide intro) — see internal/coach/scorer.go.
SELECT
    cp.user_id, cp.name, cp.photo_ref, cp.bio, cp.subcategory, cp.delivery_mode,
    cp.price_per_session, cp.experience_years, cp.location, cp.audience_types,
    cp.batch_types, cp.verification_status, cp.created_at,
    (cp.created_at > now() - interval '30 days') AS is_new,
    COALESCE(itr.interested_count, 0)::int AS interested_count,
    COALESCE(rs.responsive_tier, 'STANDARD') AS responsive_tier
FROM coach_profiles cp
LEFT JOIN (
    SELECT coach_user_id, COUNT(*) AS interested_count
    FROM interests GROUP BY coach_user_id
) itr ON itr.coach_user_id = cp.user_id
LEFT JOIN responsiveness_stats rs ON rs.coach_user_id = cp.user_id
WHERE cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL
  AND cp.availability_set
  AND (sqlc.narg('category_id')::text IS NULL OR EXISTS (
        SELECT 1 FROM coach_categories cc
        WHERE cc.coach_user_id = cp.user_id AND cc.category_id = sqlc.narg('category_id')
      ));

-- name: GetCoachByID :one
SELECT
    cp.user_id, cp.name, cp.photo_ref, cp.bio, cp.subcategory, cp.delivery_mode,
    cp.price_per_session, cp.experience_years, cp.location, cp.audience_types,
    cp.batch_types, cp.verification_status, cp.created_at, cp.availability_set,
    (cp.created_at > now() - interval '30 days') AS is_new,
    COALESCE(itr.interested_count, 0)::int AS interested_count,
    COALESCE(rs.responsive_tier, 'STANDARD') AS responsive_tier
FROM coach_profiles cp
LEFT JOIN (
    SELECT coach_user_id, COUNT(*) AS interested_count
    FROM interests GROUP BY coach_user_id
) itr ON itr.coach_user_id = cp.user_id
LEFT JOIN responsiveness_stats rs ON rs.coach_user_id = cp.user_id
WHERE cp.user_id = $1
  AND cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL;

-- name: SearchCoaches :many
SELECT
    cp.user_id, cp.name, cp.photo_ref, cp.bio, cp.subcategory, cp.delivery_mode,
    cp.price_per_session, cp.experience_years, cp.location, cp.audience_types,
    cp.batch_types, cp.verification_status, cp.created_at,
    (cp.created_at > now() - interval '30 days') AS is_new,
    COALESCE(itr.interested_count, 0)::int AS interested_count,
    COALESCE(rs.responsive_tier, 'STANDARD') AS responsive_tier
FROM coach_profiles cp
LEFT JOIN (
    SELECT coach_user_id, COUNT(*) AS interested_count
    FROM interests GROUP BY coach_user_id
) itr ON itr.coach_user_id = cp.user_id
LEFT JOIN responsiveness_stats rs ON rs.coach_user_id = cp.user_id
WHERE cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL
  AND cp.availability_set
  AND (
    cp.name ILIKE '%' || sqlc.arg('query')::text || '%'
    OR cp.subcategory ILIKE '%' || sqlc.arg('query')::text || '%'
    OR EXISTS (
      SELECT 1 FROM coach_categories cc
      JOIN categories cat ON cat.id = cc.category_id
      WHERE cc.coach_user_id = cp.user_id AND cat.name ILIKE '%' || sqlc.arg('query')::text || '%'
    )
  )
ORDER BY cp.created_at DESC
LIMIT sqlc.arg('limit_count') OFFSET sqlc.arg('offset_count');

-- name: CountSearchCoaches :one
SELECT COUNT(*) FROM coach_profiles cp
WHERE cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL
  AND cp.availability_set
  AND (
    cp.name ILIKE '%' || sqlc.arg('query')::text || '%'
    OR cp.subcategory ILIKE '%' || sqlc.arg('query')::text || '%'
    OR EXISTS (
      SELECT 1 FROM coach_categories cc
      JOIN categories cat ON cat.id = cc.category_id
      WHERE cc.coach_user_id = cp.user_id AND cat.name ILIKE '%' || sqlc.arg('query')::text || '%'
    )
  );

-- Child-collection batch fetches, keyed by coach_user_id = ANY(...). Used both
-- for list endpoints (many coach ids at once, N+1-avoiding) and single-coach
-- lookups (a one-element slice) — same query either way.

-- name: ListMediaByCoachIDs :many
SELECT coach_user_id, media_ref, position FROM coaches_media
WHERE coach_user_id = ANY(sqlc.arg('coach_user_ids')::uuid[])
ORDER BY coach_user_id, position;

-- name: ListCertificationsByCoachIDs :many
SELECT id, coach_user_id, name, issuer, proof_ref FROM certifications
WHERE coach_user_id = ANY(sqlc.arg('coach_user_ids')::uuid[])
ORDER BY coach_user_id;

-- name: ListSessionPackagesByCoachIDs :many
SELECT id, coach_user_id, name, hourly_price, monthly_price, note FROM session_packages
WHERE coach_user_id = ANY(sqlc.arg('coach_user_ids')::uuid[])
ORDER BY coach_user_id;

-- name: ListSessionDaysByCoachIDs :many
SELECT coach_user_id, day_of_week FROM session_days
WHERE coach_user_id = ANY(sqlc.arg('coach_user_ids')::uuid[])
ORDER BY coach_user_id, day_of_week;

-- name: ListCategoryIDsByCoachIDs :many
SELECT coach_user_id, category_id FROM coach_categories
WHERE coach_user_id = ANY(sqlc.arg('coach_user_ids')::uuid[])
ORDER BY coach_user_id;

-- name: ListReviewRatingsByCoachIDs :many
-- Raw per-review ratings (rating is a real NOT NULL column, no aggregate) —
-- Repository averages these in Go per coach_user_id and reports rating=nil
-- when a coach has zero rows. See the file-level comment for why this isn't
-- an AVG() query.
SELECT coach_user_id, rating FROM reviews
WHERE coach_user_id = ANY(sqlc.arg('coach_user_ids')::uuid[]);

-- Coach's own editable profile (GET/PUT /me/coach-profile). No completeness
-- gate here — this is "my profile", not "look up a discoverable coach".

-- name: GetCoachProfileByUserID :one
SELECT user_id, name, photo_ref, bio, subcategory, delivery_mode, price_per_session,
       experience_years, location, availability_set, audience_types, batch_types,
       verification_status, created_at, updated_at
FROM coach_profiles WHERE user_id = $1;

-- name: StartCoachProfile :exec
-- Someone who learns already has given their name and photo. Without a price the
-- coach isn't listed yet.
INSERT INTO coach_profiles (user_id, name, photo_ref)
SELECT cop.user_id, cop.name, cop.photo_ref FROM coachee_profiles cop
WHERE cop.user_id = $1 AND btrim(cop.name) <> ''
ON CONFLICT (user_id) DO NOTHING;

-- name: UpsertCoachProfile :one
-- Full replace of every client-editable column (PUT semantics), except that
-- subcategory, delivery_mode and location keep their stored value unless the
-- matching set_* flag says the client sent the field. Losing delivery_mode
-- unlists the coach, so a client that doesn't know the field must not clear it.
-- verification_status and is_featured are absent on purpose: they're admin-set.
INSERT INTO coach_profiles (
    user_id, name, photo_ref, bio, subcategory, delivery_mode, location,
    price_per_session, experience_years, availability_set, audience_types, batch_types
) VALUES (
    sqlc.arg('user_id'), sqlc.arg('name'), sqlc.narg('photo_ref'), sqlc.arg('bio'),
    sqlc.narg('subcategory'), sqlc.narg('delivery_mode'), sqlc.narg('location'),
    sqlc.narg('price_per_session'), sqlc.narg('experience_years'), sqlc.arg('availability_set'),
    sqlc.arg('audience_types'), sqlc.arg('batch_types')
)
ON CONFLICT (user_id) DO UPDATE SET
    name              = EXCLUDED.name,
    photo_ref         = EXCLUDED.photo_ref,
    bio               = EXCLUDED.bio,
    subcategory       = CASE WHEN sqlc.arg('set_subcategory')::boolean THEN EXCLUDED.subcategory ELSE coach_profiles.subcategory END,
    delivery_mode     = CASE WHEN sqlc.arg('set_delivery_mode')::boolean THEN EXCLUDED.delivery_mode ELSE coach_profiles.delivery_mode END,
    location          = CASE WHEN sqlc.arg('set_location')::boolean THEN EXCLUDED.location ELSE coach_profiles.location END,
    price_per_session = EXCLUDED.price_per_session,
    experience_years  = EXCLUDED.experience_years,
    availability_set  = EXCLUDED.availability_set,
    audience_types    = EXCLUDED.audience_types,
    batch_types       = EXCLUDED.batch_types,
    updated_at        = now()
RETURNING user_id, name, photo_ref, bio, subcategory, delivery_mode, price_per_session,
          experience_years, location, availability_set, audience_types, batch_types,
          verification_status, created_at, updated_at;

-- Replace-all-on-update for child tables (fine at this scale per CLAUDE.md
-- conventions) — delete then reinsert inside one transaction rather than
-- diffing. All run via Repository.UpsertCoachProfile.

-- name: DeleteCoachCategories :exec
DELETE FROM coach_categories WHERE coach_user_id = $1;

-- name: InsertCoachCategory :exec
INSERT INTO coach_categories (coach_user_id, category_id) VALUES ($1, $2);

-- name: DeleteCoachMedia :exec
DELETE FROM coaches_media WHERE coach_user_id = $1;

-- name: InsertCoachMedia :exec
INSERT INTO coaches_media (coach_user_id, media_ref, position) VALUES ($1, $2, $3);

-- name: DeleteCertifications :exec
DELETE FROM certifications WHERE coach_user_id = $1;

-- name: InsertCertification :exec
INSERT INTO certifications (coach_user_id, name, issuer, proof_ref) VALUES ($1, $2, $3, $4);

-- name: DeleteSessionPackages :exec
DELETE FROM session_packages WHERE coach_user_id = $1;

-- name: InsertSessionPackage :exec
INSERT INTO session_packages (coach_user_id, name, hourly_price, monthly_price, note) VALUES ($1, $2, $3, $4, $5);

-- name: ListBookableDays :many
-- The weekdays a coach can be booked on. internal/booking owns the table.
SELECT DISTINCT day_of_week FROM booking_hours WHERE coach_user_id = $1;

-- name: DeleteSessionDays :exec
DELETE FROM session_days WHERE coach_user_id = $1;

-- name: InsertSessionDay :exec
INSERT INTO session_days (coach_user_id, day_of_week) VALUES ($1, $2);

-- name: EraseCoachProfile :exec
-- The row stays: conversations and sessions show its name. Without delivery_mode
-- and price_per_session no discovery query returns it.
UPDATE coach_profiles
SET name = 'Deleted account', photo_ref = NULL, bio = '', subcategory = NULL, delivery_mode = NULL,
    price_per_session = NULL, experience_years = NULL, location = NULL, availability_set = false,
    audience_types = '{}', batch_types = '{}', verification_status = 'NONE', is_featured = false, updated_at = now()
WHERE user_id = $1;

-- name: ListSavedCoaches :many
-- Last saved first. A paused coach stays in the list, because the learner put
-- them there; availability_set says so.
SELECT
    cp.user_id, cp.name, cp.photo_ref, cp.bio, cp.subcategory, cp.delivery_mode,
    cp.price_per_session, cp.experience_years, cp.location, cp.audience_types,
    cp.batch_types, cp.verification_status, cp.created_at, cp.availability_set,
    (cp.created_at > now() - interval '30 days') AS is_new,
    COALESCE(itr.interested_count, 0)::int AS interested_count,
    COALESCE(rs.responsive_tier, 'STANDARD') AS responsive_tier
FROM saved_coaches sc
JOIN coach_profiles cp ON cp.user_id = sc.coach_user_id
LEFT JOIN (
    SELECT coach_user_id, COUNT(*) AS interested_count
    FROM interests GROUP BY coach_user_id
) itr ON itr.coach_user_id = cp.user_id
LEFT JOIN responsiveness_stats rs ON rs.coach_user_id = cp.user_id
WHERE sc.coachee_user_id = $1
  AND cp.delivery_mode IS NOT NULL AND cp.price_per_session IS NOT NULL
ORDER BY sc.created_at DESC, sc.coach_user_id;

-- name: SaveCoach :execrows
-- Changes no row when the list is full. Saving someone twice keeps their place.
INSERT INTO saved_coaches (coachee_user_id, coach_user_id)
SELECT sqlc.arg('coachee_user_id')::uuid, sqlc.arg('coach_user_id')::uuid
WHERE EXISTS (
        SELECT 1 FROM saved_coaches sc
        WHERE sc.coachee_user_id = sqlc.arg('coachee_user_id') AND sc.coach_user_id = sqlc.arg('coach_user_id')
      )
   OR (SELECT COUNT(*) FROM saved_coaches sc WHERE sc.coachee_user_id = sqlc.arg('coachee_user_id')) < sqlc.arg('max_count')::int
ON CONFLICT (coachee_user_id, coach_user_id) DO UPDATE SET created_at = saved_coaches.created_at;

-- name: UnsaveCoach :exec
DELETE FROM saved_coaches WHERE coachee_user_id = $1 AND coach_user_id = $2;

-- name: DeleteSavedCoachesOf :exec
-- Both what someone saved and who saved them.
DELETE FROM saved_coaches WHERE coachee_user_id = $1 OR coach_user_id = $1;

-- name: CountSessionsByCoachIDs :many
-- Sessions that took place, and with how many different people. Coaches
-- without one have no row.
SELECT coach_user_id, count(*)::int AS sessions, count(DISTINCT coachee_user_id)::int AS people FROM bookings
WHERE coach_user_id = ANY(sqlc.arg('coach_user_ids')::uuid[]) AND status = 'CONFIRMED' AND ends_at <= now()
GROUP BY coach_user_id;
