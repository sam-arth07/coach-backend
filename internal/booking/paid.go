package booking

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// SetPaid notes whether a session was paid for, which can also be in advance.
// Repeating it does nothing.
func (r *Repository) SetPaid(ctx context.Context, id uuid.UUID, paid bool) (sqlcgen.BookingDetail, error) {
	changed, err := r.q.SetBookingPaid(ctx, sqlcgen.SetBookingPaidParams{ID: id, Paid: paid})
	if err != nil {
		return sqlcgen.BookingDetail{}, fmt.Errorf("set booking paid: %w", err)
	}
	if changed == 0 {
		return sqlcgen.BookingDetail{}, apierror.New(http.StatusConflict, "SESSION_CANCELLED", "this session was cancelled")
	}
	return r.Get(ctx, id)
}

// ListUnpaid returns a page of a coach's sessions that took place and weren't
// noted as paid, and how many there are.
func (r *Repository) ListUnpaid(ctx context.Context, coachID uuid.UUID, limit, offset int32) ([]sqlcgen.BookingDetail, int64, error) {
	rows, err := r.q.ListUnpaidBookings(ctx, sqlcgen.ListUnpaidBookingsParams{CoachUserID: coachID, LimitCount: limit, OffsetCount: offset})
	if err != nil {
		return nil, 0, fmt.Errorf("list unpaid bookings: %w", err)
	}
	earnings, err := r.Earnings(ctx, coachID)
	return rows, earnings.UnpaidSessions, err
}

// Earnings adds up a coach's sessions that took place.
func (r *Repository) Earnings(ctx context.Context, coachID uuid.UUID) (Earnings, error) {
	e, err := r.q.GetEarnings(ctx, coachID)
	if err != nil {
		return Earnings{}, fmt.Errorf("get earnings: %w", err)
	}
	return Earnings{
		UnpaidSessions: e.UnpaidSessions, UnpaidAmount: e.UnpaidAmount,
		MonthSessions: e.MonthSessions, MonthAmount: e.MonthAmount,
	}, nil
}
