package booking

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"
	_ "time/tzdata" // the production image has no zone files

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// Inbox puts a message in the pair's conversation inside the caller's
// transaction, so nobody has to open the sessions list to notice a change.
// Implemented by internal/messaging.
type Inbox interface {
	// AddCoacheeMessage also starts the conversation if there is none, and
	// refuses to when the coach paused new coachees.
	AddCoacheeMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) error
	AddCoachMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) error
}

// SessionDays keeps the days on the coach's public profile the same as the
// days they can be booked on. Implemented by internal/coach.
type SessionDays interface {
	ReplaceSessionDays(ctx context.Context, tx pgx.Tx, coachUserID uuid.UUID, days []string) error
}

var (
	errSlotTaken = apierror.New(http.StatusConflict, "SLOT_TAKEN", "this time is no longer free")
	// errTooMany stops one person from holding a coach's whole calendar.
	errTooMany = apierror.New(http.StatusConflict, "TOO_MANY_PENDING", "wait for the coach to answer your other requests first")
	errChanged = apierror.New(http.StatusConflict, "BOOKING_CHANGED", "this session can no longer be changed")
)

const maxPendingPerCoach = 3

type Repository struct {
	pool  *pgxpool.Pool
	q     *sqlcgen.Queries
	inbox Inbox
	days  SessionDays
}

func NewRepository(pool *pgxpool.Pool, inbox Inbox, days SessionDays) *Repository {
	return &Repository{pool: pool, q: sqlcgen.New(pool), inbox: inbox, days: days}
}

func (r *Repository) inTx(ctx context.Context, do func(tx pgx.Tx, q *sqlcgen.Queries) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once committed
	if err := do(tx, r.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// GetHours returns a coach's hours, empty if they never set any.
func (r *Repository) GetHours(ctx context.Context, coachID uuid.UUID) (Hours, error) {
	hours := Hours{Windows: []Window{}}
	settings, err := r.q.GetBookingSettings(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return hours, nil
	}
	if err != nil {
		return Hours{}, fmt.Errorf("get booking settings: %w", err)
	}
	minutes := int(settings.SessionMinutes)
	hours.TimeZone, hours.SessionMinutes = &settings.TimeZone, &minutes

	rows, err := r.q.ListBookingHours(ctx, coachID)
	if err != nil {
		return Hours{}, fmt.Errorf("list booking hours: %w", err)
	}
	for _, row := range rows {
		hours.Windows = append(hours.Windows, Window{Day: row.DayOfWeek, StartMinute: int(row.StartMinute), EndMinute: int(row.EndMinute)})
	}
	return hours, nil
}

// SetHours replaces a coach's hours, which must have passed validateHours.
// Sessions that are already booked stay as they are.
func (r *Repository) SetHours(ctx context.Context, coachID uuid.UUID, hours Hours) error {
	return r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if _, err := q.GetBookableCoach(ctx, coachID); errors.Is(err, pgx.ErrNoRows) {
			return apierror.NotFound("save your coach profile first")
		} else if err != nil {
			return fmt.Errorf("get coach: %w", err)
		}
		// Also locks the row, so two saves at once can't mix their windows.
		if err := q.UpsertBookingSettings(ctx, sqlcgen.UpsertBookingSettingsParams{
			CoachUserID: coachID, TimeZone: *hours.TimeZone, SessionMinutes: int32(*hours.SessionMinutes), //nolint:gosec // validated, at most 90
		}); err != nil {
			return fmt.Errorf("save booking settings: %w", err)
		}
		if err := q.DeleteBookingHours(ctx, coachID); err != nil {
			return fmt.Errorf("delete booking hours: %w", err)
		}
		var days []string
		for _, w := range hours.Windows {
			if err := q.InsertBookingHours(ctx, sqlcgen.InsertBookingHoursParams{
				CoachUserID: coachID, DayOfWeek: w.Day,
				StartMinute: int32(w.StartMinute), EndMinute: int32(w.EndMinute), //nolint:gosec // validated, at most 1440
			}); err != nil {
				return fmt.Errorf("insert booking hours: %w", err)
			}
			if !slices.Contains(days, w.Day) {
				days = append(days, w.Day)
			}
		}
		if len(days) == 0 {
			return nil // not bookable in the app, which says nothing about when they teach
		}
		return r.days.ReplaceSessionDays(ctx, tx, coachID, days)
	})
}

// schedule is everything needed to decide which times are free.
type schedule struct {
	loc          *time.Location
	length       time.Duration
	deliveryMode string // REMOTE | IN_PERSON | BOTH
	price        int32
	slots        []time.Time
}

// getSchedule returns nil when the coach can't be booked: no hours, or a
// profile without the price and place a booking records.
func (r *Repository) getSchedule(ctx context.Context, coachID uuid.UUID) (*schedule, error) {
	coach, err := r.q.GetBookableCoach(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apierror.NotFound("coach not found")
	}
	if err != nil {
		return nil, fmt.Errorf("get coach: %w", err)
	}
	hours, err := r.GetHours(ctx, coachID)
	if err != nil {
		return nil, err
	}
	if len(hours.Windows) == 0 || coach.DeliveryMode == nil || coach.PricePerSession == nil {
		return nil, nil //nolint:nilnil // documented above
	}
	loc, err := time.LoadLocation(*hours.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("load time zone: %w", err)
	}

	now := time.Now()
	rows, err := r.q.ListTakenTimes(ctx, sqlcgen.ListTakenTimesParams{
		CoachUserID: coachID, FromTime: timestamp(now), ToTime: timestamp(now.AddDate(0, 0, bookingDays+1)),
	})
	if err != nil {
		return nil, fmt.Errorf("list taken times: %w", err)
	}
	taken := make([]interval, len(rows))
	for i, row := range rows {
		taken[i] = interval{row.StartsAt.Time, row.EndsAt.Time}
	}
	windows := make([]window, len(hours.Windows))
	for i, w := range hours.Windows {
		windows[i] = window{weekdays[w.Day], w.StartMinute, w.EndMinute}
	}
	length := time.Duration(*hours.SessionMinutes) * time.Minute
	return &schedule{
		loc: loc, length: length, deliveryMode: *coach.DeliveryMode, price: *coach.PricePerSession,
		slots: freeSlots(now, loc, length, windows, taken),
	}, nil
}

// FreeSlots lists the times a coach can be booked at.
func (r *Repository) FreeSlots(ctx context.Context, coachID uuid.UUID) (Slots, error) {
	out := Slots{StartsAtEpochMs: []int64{}}
	s, err := r.getSchedule(ctx, coachID)
	if err != nil || s == nil {
		return out, err
	}
	minutes := int(s.length / time.Minute)
	out.SessionMinutes = &minutes
	for _, slot := range s.slots {
		out.StartsAtEpochMs = append(out.StartsAtEpochMs, slot.UnixMilli())
	}
	return out, nil
}

// request is a coachee asking for a session. DeliveryMode may be empty when
// the coach offers only one.
type request struct {
	coachID, coacheeID uuid.UUID
	startsAt           time.Time
	deliveryMode       string
	note               string
	requestID          *uuid.UUID
}

// Create asks a coach for a session and tells them in the chat, in one
// transaction. The time is held from here on. Repeating a requestID returns
// the booking it already made, with created false.
func (r *Repository) Create(ctx context.Context, req request) (b sqlcgen.BookingDetail, created bool, err error) {
	s, err := r.getSchedule(ctx, req.coachID)
	if err != nil {
		return sqlcgen.BookingDetail{}, false, err
	}
	// After looking at the free times: if an earlier attempt took this one, its
	// booking is there to be found.
	if id, err := r.findByRequestID(ctx, r.q, req); err != nil {
		return sqlcgen.BookingDetail{}, false, err
	} else if id != uuid.Nil {
		b, err := r.Get(ctx, id)
		return b, false, err
	}
	if s == nil || !slices.ContainsFunc(s.slots, req.startsAt.Equal) {
		return sqlcgen.BookingDetail{}, false, errSlotTaken
	}
	mode, err := chooseMode(s.deliveryMode, req.deliveryMode)
	if err != nil {
		return sqlcgen.BookingDetail{}, false, err
	}

	var id uuid.UUID
	err = r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		text := "Session request: " + sessionTime(req.startsAt, s.loc) + modeLabel(mode)
		if req.note != "" {
			text += "\n" + req.note
		}
		// First, because it locks the pair's conversation. The two checks after
		// it then can't be passed twice by requests sent at the same moment.
		if err := r.inbox.AddCoacheeMessage(ctx, tx, req.coachID, req.coacheeID, text); err != nil {
			return fmt.Errorf("tell the coach: %w", err)
		}
		if existing, err := r.findByRequestID(ctx, q, req); err != nil {
			return err
		} else if existing != uuid.Nil {
			id = existing
			return errAlreadyBooked
		}
		waiting, err := q.CountPendingBookings(ctx, sqlcgen.CountPendingBookingsParams{CoachUserID: req.coachID, CoacheeUserID: req.coacheeID})
		if err != nil {
			return fmt.Errorf("count pending bookings: %w", err)
		}
		if waiting >= maxPendingPerCoach {
			return errTooMany
		}
		id, err = q.InsertBooking(ctx, sqlcgen.InsertBookingParams{
			CoachUserID: req.coachID, CoacheeUserID: req.coacheeID,
			StartsAt: timestamp(req.startsAt), EndsAt: timestamp(req.startsAt.Add(s.length)),
			DeliveryMode: mode, Price: s.price, Note: req.note, RequestID: optionalUUID(req.requestID),
		})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "bookings_no_overlap" {
			return errSlotTaken
		}
		if err != nil {
			return fmt.Errorf("insert booking: %w", err)
		}
		return nil
	})
	created = err == nil
	if err != nil && !errors.Is(err, errAlreadyBooked) {
		return sqlcgen.BookingDetail{}, false, err
	}
	b, err = r.Get(ctx, id)
	return b, created, err
}

// errAlreadyBooked rolls back a repeated request.
var errAlreadyBooked = errors.New("request id was already used")

func (r *Repository) findByRequestID(ctx context.Context, q *sqlcgen.Queries, req request) (uuid.UUID, error) {
	if req.requestID == nil {
		return uuid.Nil, nil
	}
	id, err := q.GetBookingIDByRequestID(ctx, sqlcgen.GetBookingIDByRequestIDParams{
		CoacheeUserID: req.coacheeID, RequestID: optionalUUID(req.requestID),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("get booking by request id: %w", err)
	}
	return id, nil
}

func chooseMode(offered, asked string) (string, error) {
	switch {
	case offered != "BOTH" && (asked == "" || asked == offered):
		return offered, nil
	case offered == "BOTH" && (asked == remote || asked == inPerson):
		return asked, nil
	default:
		return "", apierror.Validation("deliveryMode must be one the coach offers")
	}
}

func modeLabel(mode string) string {
	if mode == inPerson {
		return ", in person"
	}
	return ", online"
}

// Get returns one booking. The caller checks who may see it.
func (r *Repository) Get(ctx context.Context, id uuid.UUID) (sqlcgen.BookingDetail, error) {
	b, err := r.q.GetBooking(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return sqlcgen.BookingDetail{}, apierror.NotFound("session not found")
	}
	if err != nil {
		return sqlcgen.BookingDetail{}, fmt.Errorf("get booking: %w", err)
	}
	return b, nil
}

// List returns one side's upcoming sessions, soonest first, or the rest,
// latest first.
func (r *Repository) List(ctx context.Context, userID uuid.UUID, asCoach, upcoming bool, limit, offset int32) ([]sqlcgen.BookingDetail, int64, error) {
	var rows []sqlcgen.BookingDetail
	var total int64
	var err, countErr error
	if asCoach {
		rows, err = r.q.ListBookingsAsCoach(ctx, sqlcgen.ListBookingsAsCoachParams{CoachUserID: userID, Upcoming: upcoming, LimitCount: limit, OffsetCount: offset})
		total, countErr = r.q.CountBookingsAsCoach(ctx, sqlcgen.CountBookingsAsCoachParams{CoachUserID: userID, Upcoming: upcoming})
	} else {
		rows, err = r.q.ListBookingsAsCoachee(ctx, sqlcgen.ListBookingsAsCoacheeParams{CoacheeUserID: userID, Upcoming: upcoming, LimitCount: limit, OffsetCount: offset})
		total, countErr = r.q.CountBookingsAsCoachee(ctx, sqlcgen.CountBookingsAsCoacheeParams{CoacheeUserID: userID, Upcoming: upcoming})
	}
	if err := errors.Join(err, countErr); err != nil {
		return nil, 0, fmt.Errorf("list bookings: %w", err)
	}
	return rows, total, nil
}

// change moves a booking to another status.
type change struct {
	to      string
	from    []string
	byCoach bool
	message string // what it says in the chat, before the session's time
	reason  string
}

// Apply makes a change to a booking that hasn't started and tells the other
// side. Repeating a change that was already made does nothing.
func (r *Repository) Apply(ctx context.Context, b sqlcgen.BookingDetail, c change) (sqlcgen.BookingDetail, error) {
	if c.alreadyMade(b) {
		return b, nil
	}
	loc := time.UTC
	if hours, err := r.GetHours(ctx, b.CoachUserID); err != nil {
		return sqlcgen.BookingDetail{}, err
	} else if hours.TimeZone != nil {
		if l, err := time.LoadLocation(*hours.TimeZone); err == nil {
			loc = l
		}
	}
	text := c.message + ": " + sessionTime(b.StartsAt.Time, loc)
	if c.reason != "" {
		text += "\n" + c.reason
	}

	err := r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		// The conversation is locked before the booking here and in Create, so
		// the two can't wait for each other.
		tell := r.inbox.AddCoacheeMessage
		if c.byCoach {
			tell = r.inbox.AddCoachMessage
		}
		if err := tell(ctx, tx, b.CoachUserID, b.CoacheeUserID, text); err != nil {
			return fmt.Errorf("tell the other side: %w", err)
		}
		var cancelledByCoach *bool
		if c.to == cancelled {
			cancelledByCoach = &c.byCoach
		}
		changed, err := q.SetBookingStatus(ctx, sqlcgen.SetBookingStatusParams{
			ID: b.ID, NewStatus: c.to, FromStatuses: c.from, CancelledByCoach: cancelledByCoach,
		})
		if err != nil {
			return fmt.Errorf("set booking status: %w", err)
		}
		if changed == 0 {
			return errChanged
		}
		return nil
	})
	if err != nil && !errors.Is(err, errChanged) {
		return sqlcgen.BookingDetail{}, err
	}
	after, getErr := r.Get(ctx, b.ID)
	if getErr != nil {
		return sqlcgen.BookingDetail{}, getErr
	}
	// A retry that ran alongside the first attempt found it already done.
	if err != nil && !c.alreadyMade(after) {
		return sqlcgen.BookingDetail{}, err
	}
	return after, nil
}

func (c change) alreadyMade(b sqlcgen.BookingDetail) bool {
	return b.Status == c.to && (b.CancelledByCoach == nil || *b.CancelledByCoach == c.byCoach)
}

func timestamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func optionalUUID(id *uuid.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}
