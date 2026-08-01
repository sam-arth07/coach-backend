package interest

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/sqlcgen"
)

type Repository struct {
	q *sqlcgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: sqlcgen.New(pool)}
}

// CoachExists reports whether coachID references a real coach_profiles row.
// internal/interest doesn't own coach_profiles (internal/coach does) — this
// is a read-only existence check, per CLAUDE.md's ownership boundary note.
func (r *Repository) CoachExists(ctx context.Context, coachID uuid.UUID) (bool, error) {
	_, err := r.q.GetCoachProfileUserID(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check coach exists: %w", err)
	}
	return true, nil
}

// CreateInterest inserts a new lead. consentGiven is stored exactly as
// given — never defaulted or dropped, it's a compliance field (guide §9).
func (r *Repository) CreateInterest(ctx context.Context, coachID, coacheeID uuid.UUID, serviceName, message string, consentGiven bool) (sqlcgen.Interest, error) {
	row, err := r.q.CreateInterest(ctx, sqlcgen.CreateInterestParams{
		CoachUserID:   coachID,
		CoacheeUserID: pgtype.UUID{Bytes: coacheeID, Valid: true},
		ServiceName:   serviceName,
		Message:       message,
		ConsentGiven:  consentGiven,
	})
	if err != nil {
		return sqlcgen.Interest{}, fmt.Errorf("create interest: %w", err)
	}
	return row, nil
}
