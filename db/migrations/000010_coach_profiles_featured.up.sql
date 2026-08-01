-- Editorial/curated flag for GET /coaches/featured (guide §5.1). v1 has no
-- admin UI to toggle this — it's set directly against the DB, same scope as
-- verification_status in guide §9 ("admin-set via direct means"). Don't build
-- a toggle endpoint for this until an admin panel PR actually needs one.
ALTER TABLE coach_profiles ADD COLUMN is_featured BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX idx_coach_profiles_featured ON coach_profiles(is_featured) WHERE is_featured = true;
