// Package review owns the reviews table: coachees leave a rating + comment
// on a coach's profile. internal/coach reads this same table independently
// (for the rating/ratingCount aggregate on the marketplace Coach DTO) — see
// CLAUDE.md's ownership-boundary note. This package only ever writes reviews;
// it reads coach_profiles (does the coach exist), threads (may this coachee
// review them) and coachee_profiles (the name to show).
package review

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/apierror"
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

// HasContacted reports whether the coachee has a conversation with the coach.
func (r *Repository) HasContacted(ctx context.Context, coachUserID, coacheeUserID uuid.UUID) (bool, error) {
	has, err := r.q.HasThreadWithCoach(ctx, sqlcgen.HasThreadWithCoachParams{
		CoachUserID:   coachUserID,
		CoacheeUserID: coacheeUserID,
	})
	if err != nil {
		return false, fmt.Errorf("check contact with coach: %w", err)
	}
	return has, nil
}

// SaveReview creates the coachee's review of a coach, or edits it if they
// already left one.
func (r *Repository) SaveReview(ctx context.Context, arg sqlcgen.UpsertReviewParams) (sqlcgen.UpsertReviewRow, error) {
	row, err := r.q.UpsertReview(ctx, arg)
	if err != nil {
		return sqlcgen.UpsertReviewRow{}, fmt.Errorf("save review: %w", err)
	}
	return row, nil
}

// GetReviewBy returns the coachee's own review of a coach, or nil if they
// haven't left one.
func (r *Repository) GetReviewBy(ctx context.Context, coachUserID, coacheeUserID uuid.UUID) (*sqlcgen.GetReviewByCoacheeRow, error) {
	row, err := r.q.GetReviewByCoachee(ctx, sqlcgen.GetReviewByCoacheeParams{
		CoachUserID:   coachUserID,
		CoacheeUserID: pgtype.UUID{Bytes: coacheeUserID, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get own review: %w", err)
	}
	return &row, nil
}

func (r *Repository) ListReviews(ctx context.Context, coachUserID uuid.UUID, limit, offset int32) ([]sqlcgen.ListReviewsByCoachRow, error) {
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

var (
	errReviewNotFound = apierror.NotFound("review not found")
	errReviewChanged  = apierror.New(http.StatusConflict, "REVIEW_CHANGED", "the learner has changed this review")
)

// SetReply saves the coach's answer to a review they received, replacing an
// earlier one, as long as the review still has the rating and comment in arg.
func (r *Repository) SetReply(ctx context.Context, arg sqlcgen.SetReviewReplyParams) error {
	unchanged, err := r.q.SetReviewReply(ctx, arg)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return errReviewNotFound
	case err != nil:
		return fmt.Errorf("save reply: %w", err)
	case !unchanged:
		return errReviewChanged
	}
	return nil
}

// EraseUser removes the reviews a coach received, and the name from those a
// coachee wrote. Part of deleting an account.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	q := r.q.WithTx(tx)
	if err := errors.Join(q.DeleteReviewsOfCoach(ctx, userID), q.EraseReviewerName(ctx, pgtype.UUID{Bytes: userID, Valid: true})); err != nil {
		return fmt.Errorf("erase reviews: %w", err)
	}
	return nil
}
