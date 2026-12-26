package booking

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/sqlcgen"
)

// reminderNotice is how long before a session both sides are reminded of it.
const reminderNotice = time.Hour

// ReminderSender tells both sides of a session that it starts soon. Implemented
// by internal/notification.
type ReminderSender interface {
	SessionSoon(ctx context.Context, tx pgx.Tx, session sqlcgen.BookingDetail) error
	// Wake is called once the transactions of SessionSoon have committed.
	Wake()
}

type Reminders struct {
	pool   *pgxpool.Pool
	sender ReminderSender
}

func NewReminders(pool *pgxpool.Pool, sender ReminderSender) *Reminders {
	return &Reminders{pool: pool, sender: sender}
}

// Sweep reminds people of the sessions that start within the hour, each one
// once. A server that slept through that moment does it when it wakes, unless
// the session has started.
func (r *Reminders) Sweep(ctx context.Context) error {
	reminded := 0
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := sqlcgen.New(tx)
		ids, err := q.MarkReminded(ctx, pgtype.Interval{Microseconds: reminderNotice.Microseconds(), Valid: true})
		if err != nil {
			return fmt.Errorf("mark reminded: %w", err)
		}
		for _, id := range ids {
			session, err := q.GetBooking(ctx, id)
			if err != nil {
				return fmt.Errorf("get booking %s: %w", id, err)
			}
			if err := r.sender.SessionSoon(ctx, tx, session); err != nil {
				return fmt.Errorf("remind of booking %s: %w", id, err)
			}
		}
		reminded = len(ids)
		return nil
	})
	if err != nil {
		return fmt.Errorf("session reminders: %w", err)
	}
	if reminded > 0 {
		r.sender.Wake()
	}
	return nil
}
