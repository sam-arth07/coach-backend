package booking

import (
	"cmp"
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
	// SendCoachMessage is AddCoachMessage for a transaction that begins with it.
	// It refuses when either account was deleted, and none can be until the end.
	SendCoachMessage(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, text string) error
}

// SessionDays keeps the days on the coach's public profile the same as the
// days they can be booked on. Implemented by internal/coach.
type SessionDays interface {
	ReplaceSessionDays(ctx context.Context, tx pgx.Tx, coachUserID uuid.UUID, days []string) error
}

var (
	errSlotTaken = apierror.New(http.StatusConflict, "SLOT_TAKEN", "this time is no longer free")
	// errTooMany stops one person from filling a coach's whole calendar.
	errTooMany = apierror.New(http.StatusConflict, "TOO_MANY_SESSIONS",
		fmt.Sprintf("you can have up to %d sessions booked with this coach", maxUpcomingPerCoach))
	errLaterSlotTaken = apierror.New(http.StatusConflict, "LATER_SLOT_TAKEN", "one of the later weeks is no longer free")
	errStarted        = apierror.New(http.StatusConflict, "SESSION_STARTED", "this session has started and can't be cancelled")
	errNotSuggested   = apierror.New(http.StatusConflict, "NOT_SUGGESTED", "this time was booked or taken back already")
	errCannotMove     = apierror.New(http.StatusConflict, "SESSION_CHANGED",
		"this session has started, or was cancelled or moved meanwhile")
)

const maxUpcomingPerCoach = 5

type Repository struct {
	pool     *pgxpool.Pool
	q        *sqlcgen.Queries
	inbox    Inbox
	days     SessionDays
	notifier Notifier
}

func NewRepository(pool *pgxpool.Pool, inbox Inbox, days SessionDays, notifier Notifier) *Repository {
	return &Repository{pool: pool, q: sqlcgen.New(pool), inbox: inbox, days: days, notifier: notifier}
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
	hours := Hours{Windows: []Window{}, DaysOff: []string{}, MeetingLink: new(string), Address: new(string)}
	settings, err := r.q.GetBookingSettings(ctx, coachID)
	if errors.Is(err, pgx.ErrNoRows) {
		return hours, nil
	}
	if err != nil {
		return Hours{}, fmt.Errorf("get booking settings: %w", err)
	}
	minutes := int(settings.SessionMinutes)
	hours.TimeZone, hours.SessionMinutes, hours.MeetingLink = &settings.TimeZone, &minutes, &settings.MeetingLink
	hours.Address = &settings.Address

	rows, err := r.q.ListBookingHours(ctx, coachID)
	if err != nil {
		return Hours{}, fmt.Errorf("list booking hours: %w", err)
	}
	for _, row := range rows {
		hours.Windows = append(hours.Windows, Window{Day: row.DayOfWeek, StartMinute: int(row.StartMinute), EndMinute: int(row.EndMinute)})
	}

	loc, err := time.LoadLocation(settings.TimeZone)
	if err != nil {
		return Hours{}, fmt.Errorf("load time zone: %w", err)
	}
	daysOff, err := r.q.ListDaysOff(ctx, coachID)
	if err != nil {
		return Hours{}, fmt.Errorf("list days off: %w", err)
	}
	today := time.Now().In(loc).Format(time.DateOnly)
	for _, day := range daysOff {
		if day >= today {
			hours.DaysOff = append(hours.DaysOff, day)
		}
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
			MeetingLink: hours.MeetingLink,
			Address:     hours.Address,
		}); err != nil {
			return fmt.Errorf("save booking settings: %w", err)
		}
		if err := q.DeleteBookingHours(ctx, coachID); err != nil {
			return fmt.Errorf("delete booking hours: %w", err)
		}
		if hours.DaysOff != nil {
			if err := q.DeleteDaysOff(ctx, coachID); err != nil {
				return fmt.Errorf("delete days off: %w", err)
			}
			if err := q.InsertDaysOff(ctx, sqlcgen.InsertDaysOffParams{CoachUserID: coachID, Days: hours.DaysOff}); err != nil {
				return fmt.Errorf("insert days off: %w", err)
			}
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
	closed       []time.Time // would be free if the coach hadn't closed them
	daysOff      []string
	busy         []interval // sessions and times that the coach closed
}

// getSchedule returns nil when the coach can't be booked: no hours, or a
// profile without the price and place a booking records. For a session that is
// being moved, moving is its time now: it keeps that length and doesn't block
// the times around it. The slots are those of that many days from today on, or of
// the ones in daysToMove if that is more.
func (r *Repository) getSchedule(ctx context.Context, coachID uuid.UUID, moving *interval, days int) (*schedule, error) {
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

	if moving != nil {
		days = max(days, daysToMove(moving.start, loc))
	}
	now := time.Now()
	rows, err := r.q.ListTakenTimes(ctx, sqlcgen.ListTakenTimesParams{
		CoachUserID: coachID, FromTime: timestamp(now), ToTime: timestamp(now.AddDate(0, 0, days+1)),
	})
	if err != nil {
		return nil, fmt.Errorf("list taken times: %w", err)
	}
	length := time.Duration(*hours.SessionMinutes) * time.Minute
	if moving != nil {
		length = moving.end.Sub(moving.start)
	}
	taken := make([]interval, 0, len(rows))
	for _, row := range rows {
		if moving == nil || !row.StartsAt.Time.Equal(moving.start) {
			taken = append(taken, interval{row.StartsAt.Time, row.EndsAt.Time})
		}
	}
	windows := make([]window, len(hours.Windows))
	for i, w := range hours.Windows {
		windows[i] = window{weekdays[w.Day], w.StartMinute, w.EndMinute}
	}
	slots := freeSlots(now, loc, length, windows, hours.DaysOff, taken, days)
	if moving != nil {
		slots = slices.DeleteFunc(slots, moving.start.Equal)
	}
	closedTimes, err := r.closedTimes(ctx, coachID)
	if err != nil {
		return nil, err
	}
	s := &schedule{
		loc: loc, length: length, deliveryMode: *coach.DeliveryMode, price: *coach.PricePerSession,
		daysOff: hours.DaysOff, busy: slices.Concat(taken, closedTimes),
	}
	for _, start := range slots {
		if slices.ContainsFunc(closedTimes, interval{start, start.Add(length)}.overlaps) {
			s.closed = append(s.closed, start)
		} else {
			s.slots = append(s.slots, start)
		}
	}
	return s, nil
}

func (r *Repository) closedTimes(ctx context.Context, coachID uuid.UUID) ([]interval, error) {
	rows, err := r.q.ListClosedTimes(ctx, sqlcgen.ListClosedTimesParams{CoachUserID: coachID, FromTime: timestamp(time.Now())})
	if err != nil {
		return nil, fmt.Errorf("list closed times: %w", err)
	}
	closed := make([]interval, len(rows))
	for i, row := range rows {
		closed[i] = interval{row.StartsAt.Time, row.EndsAt.Time}
	}
	return closed, nil
}

// Times lists a coach's own times that aren't booked, closed ones included.
func (r *Repository) Times(ctx context.Context, coachID uuid.UUID) (Times, error) {
	out := Times{Times: []Time{}}
	// Someone who has no profile yet has no hours either, which isn't an error here.
	if hours, err := r.GetHours(ctx, coachID); err != nil || len(hours.Windows) == 0 {
		return out, err
	}
	s, err := r.getSchedule(ctx, coachID, nil, maxBookingDays)
	if err != nil || s == nil {
		return out, err
	}
	minutes := int(s.length / time.Minute)
	out.SessionMinutes = &minutes
	for _, t := range s.slots {
		out.Times = append(out.Times, Time{StartsAtEpochMs: t.UnixMilli()})
	}
	for _, t := range s.closed {
		out.Times = append(out.Times, Time{StartsAtEpochMs: t.UnixMilli(), Closed: true})
	}
	slices.SortFunc(out.Times, func(a, b Time) int { return cmp.Compare(a.StartsAtEpochMs, b.StartsAtEpochMs) })
	return out, nil
}

// SetClosed takes one of the coach's times off the ones that can be booked, or
// puts it back. A learner who books it at the same moment keeps their session.
func (r *Repository) SetClosed(ctx context.Context, coachID uuid.UUID, startsAt time.Time, closed bool) error {
	s, err := r.getSchedule(ctx, coachID, nil, maxBookingDays)
	if err != nil {
		return err
	}
	if s == nil {
		return errSlotTaken
	}
	isClosed := slices.ContainsFunc(s.closed, startsAt.Equal)
	switch {
	case !isClosed && !slices.ContainsFunc(s.slots, startsAt.Equal):
		return errSlotTaken
	case isClosed == closed:
		return nil
	case !closed:
		if err := r.q.OpenTime(ctx, sqlcgen.OpenTimeParams{
			CoachUserID: coachID, FromTime: timestamp(startsAt), ToTime: timestamp(startsAt.Add(s.length)),
		}); err != nil {
			return fmt.Errorf("open time: %w", err)
		}
		return nil
	}
	if err := r.q.CloseTime(ctx, sqlcgen.CloseTimeParams{
		CoachUserID: coachID, StartsAt: timestamp(startsAt), EndsAt: timestamp(startsAt.Add(s.length)),
	}); err != nil {
		return fmt.Errorf("close time: %w", err)
	}
	if err := r.q.DeletePastClosedTimes(ctx, coachID); err != nil {
		return fmt.Errorf("delete past closed times: %w", err)
	}
	return nil
}

// FreeSlots lists the times a coach can be booked at.
func (r *Repository) FreeSlots(ctx context.Context, coachID uuid.UUID) (Slots, error) {
	return r.freeSlots(ctx, coachID, nil, bookingDays)
}

// FreeTimes implements coach.Calendar.
func (r *Repository) FreeTimes(ctx context.Context, coachID uuid.UUID) ([]time.Time, error) {
	s, err := r.getSchedule(ctx, coachID, nil, bookingDays)
	if err != nil || s == nil {
		return nil, err
	}
	times := make([]time.Time, len(s.slots))
	for i, slot := range s.slots {
		times[i] = slot.In(s.loc)
	}
	return times, nil
}

// weeklyAfter lists the free times at the same hour on the same weekday in the
// weeks after start. By the coach's clock, so 7:00 stays 7:00.
func (s *schedule) weeklyAfter(start time.Time) []time.Time {
	var out []time.Time
	for week := 1; week <= laterWeeks; week++ {
		t := start.In(s.loc).AddDate(0, 0, 7*week)
		if slices.ContainsFunc(s.slots, t.Equal) {
			out = append(out, t)
		}
	}
	return out
}

// LaterSlots lists what weeklyAfter does for a session that starts at start.
func (r *Repository) LaterSlots(ctx context.Context, coachID uuid.UUID, start time.Time) (Slots, error) {
	out := Slots{StartsAtEpochMs: []int64{}}
	s, err := r.getSchedule(ctx, coachID, nil, maxBookingDays)
	if err != nil || s == nil {
		return out, err
	}
	minutes := int(s.length / time.Minute)
	out.SessionMinutes = &minutes
	for _, t := range s.weeklyAfter(start) {
		out.StartsAtEpochMs = append(out.StartsAtEpochMs, t.UnixMilli())
	}
	return out, nil
}

// SlotsToMove lists the other times a session can have.
func (r *Repository) SlotsToMove(ctx context.Context, b sqlcgen.BookingDetail) (Slots, error) {
	if !canMove(b) {
		return Slots{}, errCannotMove
	}
	return r.freeSlots(ctx, b.CoachUserID, timeOf(b), bookingDays)
}

func canMove(b sqlcgen.BookingDetail) bool {
	return b.Status != cancelled && b.StartsAt.Time.After(time.Now())
}

// daysToMove is how far ahead the times to move a session to can be. Only one
// that was booked weeks ahead gets more than the usual days: up to a week after it.
func daysToMove(start time.Time, loc *time.Location) int {
	ahead := daysAhead(start, loc)
	if ahead < bookingDays {
		return bookingDays
	}
	return min(ahead+8, maxBookingDays)
}

func timeOf(b sqlcgen.BookingDetail) *interval { return &interval{b.StartsAt.Time, b.EndsAt.Time} }

func (r *Repository) freeSlots(ctx context.Context, coachID uuid.UUID, moving *interval, days int) (Slots, error) {
	out := Slots{StartsAtEpochMs: []int64{}}
	s, err := r.getSchedule(ctx, coachID, moving, days)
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

// SuggestionText implements messaging.Calendar. The time can be outside the
// coach's hours, and then only this learner can book it. It isn't held either way.
func (r *Repository) SuggestionText(ctx context.Context, coachID uuid.UUID, startsAt time.Time) (string, error) {
	s, err := r.getSchedule(ctx, coachID, nil, bookingDays)
	if err != nil {
		return "", err
	}
	if s == nil {
		return "", errSlotTaken
	}
	if !slices.ContainsFunc(s.slots, startsAt.Equal) {
		if startsAt.UnixMilli()%suggestionStep.Milliseconds() != 0 {
			return "", apierror.Validation("suggest a time on a full five minutes")
		}
		if !s.canSuggest(startsAt) {
			return "", errSlotTaken
		}
	}
	return "How about " + sessionTime(startsAt, s.loc) + "?", nil
}

// WithdrawalText implements messaging.Calendar.
func (r *Repository) WithdrawalText(ctx context.Context, coachID uuid.UUID, startsAt time.Time) (string, error) {
	hours, err := r.GetHours(ctx, coachID)
	if err != nil {
		return "", err
	}
	if hours.TimeZone == nil {
		return "", errNotSuggested
	}
	loc, err := time.LoadLocation(*hours.TimeZone)
	if err != nil {
		return "", fmt.Errorf("load time zone: %w", err)
	}
	return sessionTime(startsAt, loc) + " doesn't work for me after all.", nil
}

// CheckSuggested implements messaging.Calendar. The learner may not be able to
// book the time right now, such as on a day off. It is still suggested then,
// because they can again once the day off is removed.
func (r *Repository) CheckSuggested(ctx context.Context, tx pgx.Tx, coachID, coacheeID uuid.UUID, startsAt time.Time) error {
	times, err := listSuggested(ctx, r.q.WithTx(tx), coachID, coacheeID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(times, startsAt.Equal) {
		return errNotSuggested
	}
	return nil
}

// SuggestedSlots lists the times the coach suggested to this learner that can still be booked.
func (r *Repository) SuggestedSlots(ctx context.Context, coachID, coacheeID uuid.UUID) (Slots, error) {
	out := Slots{StartsAtEpochMs: []int64{}}
	s, err := r.getSchedule(ctx, coachID, nil, bookingDays)
	if err != nil || s == nil {
		return out, err
	}
	minutes := int(s.length / time.Minute)
	out.SessionMinutes = &minutes
	times, err := r.suggestedTimes(ctx, s, coachID, coacheeID)
	for _, t := range times {
		out.StartsAtEpochMs = append(out.StartsAtEpochMs, t.UnixMilli())
	}
	return out, err
}

// suggestedTimes lists the suggestions that this learner can book.
func (r *Repository) suggestedTimes(ctx context.Context, s *schedule, coachID, coacheeID uuid.UUID) ([]time.Time, error) {
	times, err := listSuggested(ctx, r.q, coachID, coacheeID)
	return slices.DeleteFunc(times, func(t time.Time) bool { return !s.canSuggest(t) }), err
}

// listSuggested lists the coming times that the coach suggested to this learner
// and hasn't taken back, whether they can be booked or not.
func listSuggested(ctx context.Context, q *sqlcgen.Queries, coachID, coacheeID uuid.UUID) ([]time.Time, error) {
	rows, err := q.ListSuggestedTimes(ctx, sqlcgen.ListSuggestedTimesParams{
		CoachUserID: coachID, CoacheeUserID: coacheeID, FromTime: timestamp(time.Now()),
	})
	if err != nil {
		return nil, fmt.Errorf("list suggested times: %w", err)
	}
	times := make([]time.Time, len(rows))
	for i, row := range rows {
		times[i] = row.Time
	}
	return times, nil
}

// request is a coachee booking a session. DeliveryMode may be empty when
// the coach offers only one.
type request struct {
	coachID, coacheeID uuid.UUID
	startsAt           time.Time
	later              []time.Time // the same time in later weeks, to book along with it
	deliveryMode       string
	note               string
	requestID          *uuid.UUID
}

// days is how far ahead the times of the request can be.
func (req request) days() int {
	if len(req.later) == 0 {
		return bookingDays
	}
	return maxBookingDays
}

// Create books a session, along with any later ones, and tells both sides in the chat, in one transaction.
// The coach doesn't have to accept it, but can cancel it. Repeating a requestID returns
// the first booking it already made, with created false.
func (r *Repository) Create(ctx context.Context, req request) (b sqlcgen.BookingDetail, created bool, err error) {
	s, err := r.getSchedule(ctx, req.coachID, nil, req.days())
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
	if ok, err := r.canBook(ctx, s, req); err != nil {
		return sqlcgen.BookingDetail{}, false, err
	} else if !ok {
		// An earlier attempt may have finished since, and booked the time it was suggested.
		if id, err := r.findByRequestID(ctx, r.q, req); err != nil || id == uuid.Nil {
			return sqlcgen.BookingDetail{}, false, cmp.Or(err, error(errSlotTaken))
		} else {
			b, err := r.Get(ctx, id)
			return b, false, err
		}
	}
	weekly := s.weeklyAfter(req.startsAt)
	for _, later := range req.later {
		if !slices.ContainsFunc(weekly, later.Equal) {
			return sqlcgen.BookingDetail{}, false, errLaterSlotTaken
		}
	}
	mode, err := chooseMode(s.deliveryMode, req.deliveryMode)
	if err != nil {
		return sqlcgen.BookingDetail{}, false, err
	}

	var id uuid.UUID
	err = r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		when := sessionTime(req.startsAt, s.loc) + modeLabel(mode)
		for _, later := range req.later {
			when += "\nand " + sessionTime(later, s.loc)
		}
		text := "Session booked: " + when
		if req.note != "" {
			text += "\n" + req.note
		}
		// First, because it locks the pair's conversation. The checks after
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
		// The coach may have taken their suggestion back since canBook.
		if !slices.ContainsFunc(s.slots, req.startsAt.Equal) {
			if err := r.CheckSuggested(ctx, tx, req.coachID, req.coacheeID, req.startsAt); errors.Is(err, errNotSuggested) {
				return errSlotTaken
			} else if err != nil {
				return err
			}
		}
		upcoming, err := q.CountUpcomingBookings(ctx, sqlcgen.CountUpcomingBookingsParams{CoachUserID: req.coachID, CoacheeUserID: req.coacheeID})
		if err != nil {
			return fmt.Errorf("count upcoming bookings: %w", err)
		}
		if int(upcoming)+1+len(req.later) > maxUpcomingPerCoach {
			return errTooMany
		}
		if err := lockOpenDays(ctx, q, req.coachID, s.loc, append([]time.Time{req.startsAt}, req.later...)...); err != nil {
			return err
		}
		var paid prepaid
		id, err = insertBooking(ctx, q, req, s, mode, req.startsAt, req.requestID, &paid)
		if isOverlap(err) {
			return errSlotTaken
		}
		if err != nil {
			return err
		}
		for _, later := range req.later {
			if _, err := insertBooking(ctx, q, req, s, mode, later, nil, &paid); isOverlap(err) {
				return errLaterSlotTaken
			} else if err != nil {
				return err
			}
		}
		// From the coach's side, so the learner gets it as a message, and the
		// conversation counts as answered in the coach's reply rate.
		if err := r.inbox.AddCoachMessage(ctx, tx, req.coachID, req.coacheeID, "Session confirmed: "+when+paid.text(1+len(req.later))); err != nil {
			return fmt.Errorf("tell the coachee: %w", err)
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

// canBook reports whether the first session of the request is at a free time, or
// at one that the coach suggested to this learner.
func (r *Repository) canBook(ctx context.Context, s *schedule, req request) (bool, error) {
	if s == nil {
		return false, nil
	}
	if slices.ContainsFunc(s.slots, req.startsAt.Equal) {
		return daysAhead(req.startsAt, s.loc) < bookingDays, nil
	}
	times, err := r.suggestedTimes(ctx, s, req.coachID, req.coacheeID)
	return slices.ContainsFunc(times, req.startsAt.Equal), err
}

// lockOpenDays locks the coach's calendar and checks that they haven't taken one
// of the days off since the free times were looked up. TakeDayOff has the same
// lock, so after this the session is there before it looks for the ones to cancel.
func lockOpenDays(ctx context.Context, q *sqlcgen.Queries, coachID uuid.UUID, loc *time.Location, starts ...time.Time) error {
	if err := q.LockBookingCalendar(ctx, coachID); err != nil {
		return fmt.Errorf("lock calendar: %w", err)
	}
	daysOff, err := q.ListDaysOff(ctx, coachID)
	if err != nil {
		return fmt.Errorf("list days off: %w", err)
	}
	for i, start := range starts {
		if !slices.Contains(daysOff, start.In(loc).Format(time.DateOnly)) {
			continue
		}
		if i > 0 {
			return errLaterSlotTaken
		}
		return errSlotTaken
	}
	return nil
}

func insertBooking(ctx context.Context, q *sqlcgen.Queries, req request, s *schedule, mode string, startsAt time.Time, requestID *uuid.UUID, paid *prepaid) (uuid.UUID, error) {
	isPrepaid, err := paid.take(ctx, q, req)
	if err != nil {
		return uuid.Nil, err
	}
	id, err := q.InsertBooking(ctx, sqlcgen.InsertBookingParams{
		CoachUserID: req.coachID, CoacheeUserID: req.coacheeID,
		StartsAt: timestamp(startsAt), EndsAt: timestamp(startsAt.Add(s.length)),
		DeliveryMode: mode, Price: s.price, Note: req.note, RequestID: optionalUUID(requestID), Prepaid: isPrepaid,
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("insert booking: %w", err)
	}
	return id, nil
}

func isOverlap(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.ConstraintName == "bookings_no_overlap"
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

// Move gives a session another free time of the coach and tells them in the
// chat. What was agreed stays: the length, the price, the place and the note. Moving it to
// the time it has does nothing, so a request can be repeated.
func (r *Repository) Move(ctx context.Context, b sqlcgen.BookingDetail, startsAt time.Time) (sqlcgen.BookingDetail, error) {
	isThere := func(b sqlcgen.BookingDetail) bool { return b.Status != cancelled && b.StartsAt.Time.Equal(startsAt) }
	if isThere(b) {
		return b, nil
	}
	if !canMove(b) {
		return sqlcgen.BookingDetail{}, errCannotMove
	}
	s, err := r.getSchedule(ctx, b.CoachUserID, timeOf(b), bookingDays)
	if err != nil {
		return sqlcgen.BookingDetail{}, err
	}
	if s == nil || !slices.ContainsFunc(s.slots, startsAt.Equal) {
		err = errSlotTaken
	} else {
		err = r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error { return r.move(ctx, tx, q, b, startsAt, s) })
	}
	if err != nil && !errors.Is(err, errSlotTaken) && !errors.Is(err, errCannotMove) {
		return sqlcgen.BookingDetail{}, err
	}
	after, getErr := r.Get(ctx, b.ID)
	if getErr != nil {
		return sqlcgen.BookingDetail{}, getErr
	}
	// An earlier attempt whose answer got lost may be what took the time.
	if err != nil && !isThere(after) {
		return sqlcgen.BookingDetail{}, err
	}
	return after, nil
}

// move locks in the same order as Create.
func (r *Repository) move(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, b sqlcgen.BookingDetail, startsAt time.Time, s *schedule) error {
	text := "Session moved: " + sessionTime(startsAt, s.loc) + "\nIt was " + sessionTime(b.StartsAt.Time, s.loc)
	if err := r.inbox.AddCoacheeMessage(ctx, tx, b.CoachUserID, b.CoacheeUserID, text); err != nil {
		return fmt.Errorf("tell the coach: %w", err)
	}
	if err := lockOpenDays(ctx, q, b.CoachUserID, s.loc, startsAt); err != nil {
		return err
	}
	changed, err := q.MoveBooking(ctx, sqlcgen.MoveBookingParams{
		ID: b.ID, StartsAt: timestamp(startsAt), EndsAt: timestamp(startsAt.Add(s.length)), MovedFrom: b.StartsAt,
	})
	if isOverlap(err) {
		return errSlotTaken
	}
	if err != nil {
		return fmt.Errorf("move booking: %w", err)
	}
	if changed == 0 {
		return errCannotMove
	}
	return r.notifier.SessionOff(ctx, tx, b)
}

// Cancel calls off a booking that hasn't started and tells the other side, with
// the reason if there is one. Cancelling a cancelled one does nothing.
func (r *Repository) Cancel(ctx context.Context, b sqlcgen.BookingDetail, byCoach bool, reason string) (sqlcgen.BookingDetail, error) {
	if b.Status == cancelled {
		return b, nil
	}
	err := r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		return r.cancel(ctx, tx, q, b, byCoach, reason)
	})
	if err != nil && !errors.Is(err, errStarted) {
		return sqlcgen.BookingDetail{}, err
	}
	after, getErr := r.Get(ctx, b.ID)
	if getErr != nil {
		return sqlcgen.BookingDetail{}, getErr
	}
	// The other side, or a retry that ran alongside, may have cancelled it first.
	if err != nil && after.Status != cancelled {
		return sqlcgen.BookingDetail{}, err
	}
	return after, nil
}

func (r *Repository) cancel(ctx context.Context, tx pgx.Tx, q *sqlcgen.Queries, b sqlcgen.BookingDetail, byCoach bool, reason string) error {
	loc := time.UTC
	settings, err := q.GetBookingSettings(ctx, b.CoachUserID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("get booking settings: %w", err)
	}
	if l, err := time.LoadLocation(settings.TimeZone); err == nil { // "" is UTC
		loc = l
	}
	text := "Session cancelled: " + sessionTime(b.StartsAt.Time, loc)
	if reason != "" {
		text += "\n" + reason
	}

	// The conversation is locked before the booking here and in Create, so the
	// two can't wait for each other.
	tell := r.inbox.AddCoacheeMessage
	if byCoach {
		tell = r.inbox.AddCoachMessage
	}
	if err := tell(ctx, tx, b.CoachUserID, b.CoacheeUserID, text); err != nil {
		return fmt.Errorf("tell the other side: %w", err)
	}
	wasPrepaid, err := q.CancelBooking(ctx, sqlcgen.CancelBookingParams{ID: b.ID, ByCoach: byCoach})
	if errors.Is(err, pgx.ErrNoRows) {
		return errStarted
	}
	if err != nil {
		return fmt.Errorf("cancel booking: %w", err)
	}
	if wasPrepaid {
		if err := q.ReturnPrepaidSession(ctx, sqlcgen.ReturnPrepaidSessionParams{CoachUserID: b.CoachUserID, CoacheeUserID: b.CoacheeUserID}); err != nil {
			return fmt.Errorf("return prepaid session: %w", err)
		}
	}
	return r.notifier.SessionOff(ctx, tx, b)
}

// EraseUser cancels the upcoming sessions of someone who deletes their account,
// so nobody turns up for one, and removes a coach's hours. Past sessions stay
// for the other side, with the coach's summary, like the messages in the chat.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	q := r.q.WithTx(tx)
	bookings, err := q.ListCancellableBookings(ctx, userID)
	if err != nil {
		return fmt.Errorf("list bookings: %w", err)
	}
	for _, b := range bookings {
		if _, err := r.cancelIfAhead(ctx, tx, b, b.CoachUserID == userID, "This account was deleted.", true); err != nil {
			return err
		}
	}
	if err := q.DeleteBookingSettings(ctx, userID); err != nil {
		return fmt.Errorf("delete booking settings: %w", err)
	}
	if err := q.DeleteFreeTimeAlertsOf(ctx, userID); err != nil {
		return fmt.Errorf("delete free time alerts: %w", err)
	}
	if err := q.DeletePrepaidSessionsOf(ctx, userID); err != nil {
		return fmt.Errorf("delete prepaid sessions: %w", err)
	}
	return nil
}

// cancelIfAhead cancels one of several bookings, and gives false for one that has
// just started or was cancelled by the other side. The savepoint takes back the
// chat message about that one. Unless evenIfMoved, it also skips one that the
// learner has moved to another time since b was read.
func (r *Repository) cancelIfAhead(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail, byCoach bool, reason string, evenIfMoved bool) (bool, error) {
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("begin savepoint: %w", err)
	}
	defer savepoint.Rollback(ctx) // no-op once committed
	err = r.cancel(ctx, savepoint, r.q.WithTx(savepoint), b, byCoach, reason)
	if errors.Is(err, errStarted) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !evenIfMoved {
		// Cancelling locked the conversation, which a move does first, so it is final now.
		after, err := r.q.WithTx(savepoint).GetBooking(ctx, b.ID)
		if err != nil {
			return false, fmt.Errorf("get booking: %w", err)
		}
		if !after.StartsAt.Time.Equal(b.StartsAt.Time) {
			return false, nil
		}
	}
	if err := savepoint.Commit(ctx); err != nil {
		return false, fmt.Errorf("release savepoint: %w", err)
	}
	return true, nil
}

func timestamp(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

func optionalUUID(id *uuid.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}
