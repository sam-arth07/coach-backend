// Package coachee owns the coachee_profiles table — the signed-in coachee's
// own editable profile. Per guide §3, CoacheeProfile is "deliberately
// sparse": no galleries, no bio, no categories, just name/photo/location.
package coachee

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/sqlcgen"
)

type Repository struct {
	q *sqlcgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: sqlcgen.New(pool)}
}

// GetProfile returns the caller's profile row. Returns pgx.ErrNoRows
// (unwrapped, per sqlc convention) if the coachee hasn't saved a profile
// yet — the handler treats that as "first access", not a 404.
func (r *Repository) GetProfile(ctx context.Context, userID uuid.UUID) (sqlcgen.CoacheeProfile, error) {
	profile, err := r.q.GetCoacheeProfile(ctx, userID)
	if err != nil {
		return sqlcgen.CoacheeProfile{}, err
	}
	return profile, nil
}

// UpsertProfile inserts or replaces the caller's profile row in one
// statement (ON CONFLICT (user_id) DO UPDATE) — no separate exists-check,
// the DB enforces the one-row-per-user invariant via the PK.
func (r *Repository) UpsertProfile(ctx context.Context, arg sqlcgen.UpsertCoacheeProfileParams) (sqlcgen.CoacheeProfile, error) {
	profile, err := r.q.UpsertCoacheeProfile(ctx, arg)
	if err != nil {
		return sqlcgen.CoacheeProfile{}, fmt.Errorf("upsert coachee profile: %w", err)
	}
	return profile, nil
}

// StartProfile gives someone who takes this role as their second one the name and
// photo of their other profile, so they aren't asked again. It leaves a profile
// that exists alone.
func (r *Repository) StartProfile(ctx context.Context, userID uuid.UUID) error {
	if err := r.q.StartCoacheeProfile(ctx, userID); err != nil {
		return fmt.Errorf("start coachee profile: %w", err)
	}
	return nil
}

// EraseUser empties the coachee profile. Part of deleting an account.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.q.WithTx(tx).EraseCoacheeProfile(ctx, userID); err != nil {
		return fmt.Errorf("erase coachee profile: %w", err)
	}
	return nil
}
