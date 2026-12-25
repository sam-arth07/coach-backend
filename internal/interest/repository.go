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

// Inbox delivers a coachee's message to a coach inside the caller's
// transaction. Implemented by internal/messaging, which owns the
// threads/messages tables; wired up in cmd/api.
type Inbox interface {
	AddCoacheeMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) error
}

type Repository struct {
	pool  *pgxpool.Pool
	q     *sqlcgen.Queries
	inbox Inbox
}

func NewRepository(pool *pgxpool.Pool, inbox Inbox) *Repository {
	return &Repository{pool: pool, q: sqlcgen.New(pool), inbox: inbox}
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

// CreateInterest records a new lead and puts its message in the coach's inbox,
// in one transaction: a lead the coach can't see is worthless, and a message
// with no lead behind it would lose the consent record. consentGiven is stored exactly as
// given — never defaulted or dropped, it's a compliance field (guide §9).
//
// If the coachee already used requestID with this coach, nothing is written and
// the earlier lead comes back with created false.
func (r *Repository) CreateInterest(ctx context.Context, coachID, coacheeID uuid.UUID, serviceName, message string, consentGiven bool, requestID *uuid.UUID) (row sqlcgen.Interest, created bool, err error) {
	var reqID pgtype.UUID
	if requestID != nil {
		reqID = pgtype.UUID{Bytes: *requestID, Valid: true}
	}
	coachee := pgtype.UUID{Bytes: coacheeID, Valid: true}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return sqlcgen.Interest{}, false, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once committed

	qtx := r.q.WithTx(tx)
	row, err = qtx.CreateInterest(ctx, sqlcgen.CreateInterestParams{
		CoachUserID:   coachID,
		CoacheeUserID: coachee,
		ServiceName:   serviceName,
		Message:       message,
		ConsentGiven:  consentGiven,
		RequestID:     reqID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		row, err = qtx.GetInterestByRequestID(ctx, sqlcgen.GetInterestByRequestIDParams{
			CoacheeUserID: coachee, CoachUserID: coachID, RequestID: reqID,
		})
		if err != nil {
			return sqlcgen.Interest{}, false, fmt.Errorf("get interest by request id: %w", err)
		}
		return row, false, nil
	}
	if err != nil {
		return sqlcgen.Interest{}, false, fmt.Errorf("create interest: %w", err)
	}
	if err := r.inbox.AddCoacheeMessage(ctx, tx, coachID, coacheeID, message); err != nil {
		return sqlcgen.Interest{}, false, fmt.Errorf("deliver interest to inbox: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return sqlcgen.Interest{}, false, fmt.Errorf("commit tx: %w", err)
	}
	return row, true, nil
}

// EraseUser removes the requests a coach received, and what a coachee wrote in
// theirs. Part of deleting an account.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	q := r.q.WithTx(tx)
	if err := errors.Join(q.DeleteInterestsForCoach(ctx, userID), q.EraseInterestMessages(ctx, pgtype.UUID{Bytes: userID, Valid: true})); err != nil {
		return fmt.Errorf("erase interests: %w", err)
	}
	return nil
}
