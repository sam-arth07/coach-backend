// Package learner is what a coach knows about a learner: how many sessions they
// had, and the coach's own note. It owns learner_notes and only reads threads,
// bookings, prepaid_sessions and practice_tasks. The note is for the coach alone; no other endpoint returns it.
package learner

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

var (
	errNotFound       = apierror.NotFound("learner not found")
	errAccountDeleted = apierror.New(http.StatusConflict, "ACCOUNT_DELETED", "this account was deleted")
)

// Learner is one learner as their coach sees them.
type Learner struct {
	SessionsDone int64 `json:"sessionsDone"`
	// LastSessionAtEpochMs is null before the first session took place.
	LastSessionAtEpochMs *int64 `json:"lastSessionAtEpochMs"`
	Note                 string `json:"note"`
	// Goal is what the learner wrote in their profile, "" if nothing.
	Goal string `json:"goal"`
	// TasksToDo is what the learner has left to practise, and TasksDone what they
	// did of it since the last session.
	TasksToDo int64 `json:"tasksToDo"`
	TasksDone int64 `json:"tasksDone"`
	// PrepaidSessions are paid for and not booked yet. internal/booking changes them.
	PrepaidSessions int32 `json:"prepaidSessions"`
}

type Repository struct {
	q *sqlcgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: sqlcgen.New(pool)}
}

// Get returns the learner of a conversation, if it is one of this coach.
func (r *Repository) Get(ctx context.Context, coachID, threadID uuid.UUID) (Learner, error) {
	row, err := r.get(ctx, coachID, threadID)
	if err != nil {
		return Learner{}, err
	}
	return toLearner(row), nil
}

func (r *Repository) get(ctx context.Context, coachID, threadID uuid.UUID) (sqlcgen.GetLearnerRow, error) {
	row, err := r.q.GetLearner(ctx, sqlcgen.GetLearnerParams{ThreadID: threadID, CoachUserID: coachID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, errNotFound
	}
	if err != nil {
		return row, fmt.Errorf("get learner: %w", err)
	}
	return row, nil
}

func toLearner(row sqlcgen.GetLearnerRow) Learner {
	return Learner{
		SessionsDone: row.SessionsDone, LastSessionAtEpochMs: epochMs(row.LastSessionAt), Note: row.Note, Goal: row.Goal,
		TasksToDo: row.TasksToDo, TasksDone: row.TasksDone, PrepaidSessions: row.PrepaidSessions,
	}
}

// SaveNote replaces the coach's note about a learner. One written while the
// learner's account is being deleted goes when account.Service sweeps up.
func (r *Repository) SaveNote(ctx context.Context, coachID, threadID uuid.UUID, text string) (Learner, error) {
	row, err := r.get(ctx, coachID, threadID)
	if err != nil {
		return Learner{}, err
	}
	if row.AccountDeleted {
		return Learner{}, errAccountDeleted
	}
	if text == "" {
		err = r.q.DeleteLearnerNote(ctx, sqlcgen.DeleteLearnerNoteParams{CoachUserID: coachID, CoacheeUserID: row.CoacheeUserID})
	} else {
		err = r.q.SaveLearnerNote(ctx, sqlcgen.SaveLearnerNoteParams{CoachUserID: coachID, CoacheeUserID: row.CoacheeUserID, Text: text})
	}
	if err != nil {
		return Learner{}, fmt.Errorf("save note: %w", err)
	}
	row.Note = text
	return toLearner(row), nil
}

// EraseUser removes the notes a user wrote and those about them. Part of
// deleting an account.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.q.WithTx(tx).DeleteLearnerNotesOfUser(ctx, userID); err != nil {
		return fmt.Errorf("delete learner notes: %w", err)
	}
	return nil
}
