package booking

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/sqlcgen"
)

// reminderNotice is how long before a session both sides are reminded of it.
const reminderNotice = time.Hour

// reviewWithin is how long after a session asking about it still makes sense.
const reviewWithin = 3 * time.Hour

// ReminderSender notifies people about their sessions. Implemented by
// internal/notification.
type ReminderSender interface {
	// SessionSoon tells both sides that it is about to start.
	SessionSoon(ctx context.Context, tx pgx.Tx, session sqlcgen.BookingDetail) error
	// SessionEnded asks the learner how it was.
	SessionEnded(ctx context.Context, tx pgx.Tx, session sqlcgen.BookingDetail) error
	// Wake is called once their transaction has committed.
	Wake()
}

type Reminders struct {
	pool   *pgxpool.Pool
	sender ReminderSender
}

func NewReminders(pool *pgxpool.Pool, sender ReminderSender) *Reminders {
	return &Reminders{pool: pool, sender: sender}
}

// Sweep reminds people of the sessions that start within the hour, and asks
// learners how the ones that just ended were, each once. A server that slept
// through that moment does it when it wakes, unless it is too late to be useful.
func (r *Reminders) Sweep(ctx context.Context) error {
	return errors.Join(
		r.tell(ctx, "session reminders", reminderNotice, (*sqlcgen.Queries).MarkReminded, r.sender.SessionSoon),
		r.tell(ctx, "review requests", reviewWithin, (*sqlcgen.Queries).MarkReviewAsked, r.sender.SessionEnded),
	)
}

// tell marks the sessions that are due and queues their notifications in one
// transaction, so nobody is told twice, also with several servers.
func (r *Reminders) tell(ctx context.Context, what string, window time.Duration,
	mark func(*sqlcgen.Queries, context.Context, pgtype.Interval) ([]uuid.UUID, error),
	send func(context.Context, pgx.Tx, sqlcgen.BookingDetail) error,
) error {
	told := 0
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		ids, err := mark(q, ctx, pgtype.Interval{Microseconds: window.Microseconds(), Valid: true})
		if err != nil {
			return fmt.Errorf("mark: %w", err)
		}
		for _, id := range ids {
			session, err := q.GetBooking(ctx, id)
			if err != nil {
				return fmt.Errorf("get booking %s: %w", id, err)
			}
			if err := send(ctx, tx, session); err != nil {
				return fmt.Errorf("booking %s: %w", id, err)
			}
		}
		told = len(ids)
		return nil
	})
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if told > 0 {
		r.sender.Wake()
	}
	return nil
}
