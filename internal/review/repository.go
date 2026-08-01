// Package review owns the reviews table: coachees leave a rating + comment
// on a coach's profile. internal/coach reads this same table independently
// (for the rating/ratingCount aggregate on the marketplace Coach DTO) — see
// CLAUDE.md's ownership-boundary note. This package only ever writes rows
// and reads coach_profiles to validate a coachId exists.
package review

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/sqlcgen"
)

type Repository struct {
	q *sqlcgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: sqlcgen.New(pool)}
}

// CoachExists reports whether coachUserID references a real coach_profiles
// row. Used to turn a bad {coachId} path param into a clean 404 instead of
// an FK-violation 500.
func (r *Repository) CoachExists(ctx context.Context, coachUserID uuid.UUID) (bool, error) {
	exists, err := r.q.CoachProfileExists(ctx, coachUserID)
	if err != nil {
		return false, fmt.Errorf("check coach exists: %w", err)
	}
	return exists, nil
}

func (r *Repository) CreateReview(ctx context.Context, arg sqlcgen.CreateReviewParams) (sqlcgen.Review, error) {
	row, err := r.q.CreateReview(ctx, arg)
	if err != nil {
		return sqlcgen.Review{}, fmt.Errorf("create review: %w", err)
	}
	return row, nil
}

func (r *Repository) ListReviews(ctx context.Context, coachUserID uuid.UUID, limit, offset int32) ([]sqlcgen.Review, error) {
	rows, err := r.q.ListReviewsByCoach(ctx, sqlcgen.ListReviewsByCoachParams{
		CoachUserID: coachUserID,
		Limit:       limit,
		Offset:      offset,
	})
	if err != nil {
		return nil, fmt.Errorf("list reviews: %w", err)
	}
	return rows, nil
}

func (r *Repository) CountReviews(ctx context.Context, coachUserID uuid.UUID) (int64, error) {
	count, err := r.q.CountReviewsByCoach(ctx, coachUserID)
	if err != nil {
		return 0, fmt.Errorf("count reviews: %w", err)
	}
	return count, nil
}
