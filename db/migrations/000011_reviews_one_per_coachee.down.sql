DROP INDEX IF EXISTS uq_reviews_coach_coachee;
INSERT INTO reviews (id, coach_user_id, coachee_user_id, coachee_name, rating, comment, created_at)
SELECT id, coach_user_id, coachee_user_id, coachee_name, rating, comment, created_at FROM reviews_superseded;
DROP TABLE reviews_superseded;
