package admin

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// Repository wraps sqlcgen.Queries for the one admin write this domain
// currently owns: flipping a coach's verification status. It intentionally
// does not reach into internal/coach's repository — the DB is shared, but
// domain code stays decoupled (see CLAUDE.md's ownership boundary example).
type Repository struct {
	q *sqlcgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: sqlcgen.New(pool)}
}

// UpdateCoachVerificationStatus sets coach_profiles.verification_status for
// the given coach. Returns apierror.ErrNotFound (via apierror.NotFound) if
// coachID doesn't match any coach_profiles row.
func (r *Repository) UpdateCoachVerificationStatus(ctx context.Context, coachID uuid.UUID, status string) error {
	_, err := r.q.UpdateCoachVerificationStatus(ctx, sqlcgen.UpdateCoachVerificationStatusParams{
		UserID:             coachID,
		VerificationStatus: status,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return apierror.NotFound("coach not found")
	}
	if err != nil {
		return fmt.Errorf("update coach verification status: %w", err)
	}
	return nil
}
