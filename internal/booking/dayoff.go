package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// maxDaysAhead is further than any session can be booked.
const maxDaysAhead = 366

// TakeDayOff makes a date one of the coach's days off and cancels the sessions
// they have on it, for a coach who is ill. The learners get the reason, which can
// be empty. It gives how many were cancelled.
//
// The day is closed first, on its own: from then on nobody can book it, so the
// sessions there are now are all of them. Repeating the call finishes one that
// stopped in between.
func (r *Repository) TakeDayOff(ctx context.Context, coachID uuid.UUID, date time.Time, reason string) (int, error) {
	day := date.Format(time.DateOnly)
	loc, err := r.closeDay(ctx, coachID, day)
	if err != nil {
		return 0, err
	}
	count := 0
	err = r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		bookings, err := q.ListCancellableBookings(ctx, coachID)
		if err != nil {
			return fmt.Errorf("list bookings: %w", err)
		}
		for _, b := range bookings {
			if b.CoachUserID != coachID || b.StartsAt.Time.In(loc).Format(time.DateOnly) != day {
				continue
			}
			wasCancelled, err := r.cancelIfAhead(ctx, tx, b, true, reason, false)
			if err != nil {
				return err
			}
			if wasCancelled {
				count++
			}
		}
		return nil
	})
	return count, err
}

// closeDay gives the time zone that the day is in, which is the one of the hours.
func (r *Repository) closeDay(ctx context.Context, coachID uuid.UUID, day string) (loc *time.Location, err error) {
	err = r.inTx(ctx, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		// Whoever books at the same moment has their session before this goes on, or finds the day closed.
		if err := q.LockBookingCalendar(ctx, coachID); err != nil {
			return fmt.Errorf("lock calendar: %w", err)
		}
		settings, err := q.GetBookingSettings(ctx, coachID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apierror.NotFound("save your session hours first")
		}
		if err != nil {
			return fmt.Errorf("get booking settings: %w", err)
		}
		if loc, err = time.LoadLocation(settings.TimeZone); err != nil {
			return fmt.Errorf("load time zone: %w", err)
		}
		now := time.Now().In(loc)
		today, last := now.Format(time.DateOnly), now.AddDate(0, 0, maxDaysAhead).Format(time.DateOnly)
		if day < today || day > last {
			return apierror.Validation("the day must be from today on, and within a year")
		}
		days, err := q.ListDaysOff(ctx, coachID)
		if err != nil {
			return fmt.Errorf("list days off: %w", err)
		}
		ahead := 0
		for _, d := range days {
			if d == day {
				return nil
			}
			if d >= today {
				ahead++
			}
		}
		if ahead >= maxDaysOff {
			return apierror.Validation(fmt.Sprintf("you can have up to %d days off", maxDaysOff))
		}
		if err := q.InsertDaysOff(ctx, sqlcgen.InsertDaysOffParams{CoachUserID: coachID, Days: []string{day}}); err != nil {
			return fmt.Errorf("insert day off: %w", err)
		}
		return nil
	})
	return loc, err
}

// putDayOff handles PUT /me/days-off/{day} with an optional {"reason": "..."}. The
// day is a date like "2026-12-28", in the time zone of the coach's hours.
func (h *Handler) putDayOff(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACH")
	if !ok {
		return
	}
	date, err := time.Parse(time.DateOnly, chi.URLParam(r, "day"))
	if err != nil {
		apierror.Write(w, r, apierror.Validation("the day must be a date like 2026-12-28"))
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	reason, err := trimmed("reason", body.Reason)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	count, err := h.repo.TakeDayOff(r.Context(), u.ID, date, reason)
	respond(w, r, http.StatusOK, DayOff{CancelledSessions: count}, err)
}
