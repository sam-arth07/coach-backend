// Package booking lets a coachee book a session in the hours a coach set. The
// coach doesn't have to accept it, and either side can cancel. It owns
// booking_settings, booking_hours, booking_days_off, booking_closed_times and bookings. No money moves through the app:
// the price is only recorded.
package booking

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/internal/platform/storage"
)

// Hours is when a coach can be booked, and the body of PUT /me/booking-hours.
// Before a coach has set any, Windows is empty and the other two are null.
type Hours struct {
	TimeZone       *string  `json:"timeZone"` // IANA name, e.g. "Asia/Kolkata"
	SessionMinutes *int     `json:"sessionMinutes"`
	Windows        []Window `json:"windows"`
	// DaysOff are the dates from today on without sessions, like "2026-12-28", in
	// the coach's time zone. A body without them, as older apps send, keeps them.
	DaysOff []string `json:"daysOff"`
	// MeetingLink is where all online sessions take place, "" without one. Only
	// people with a session see it. A body without it, as older apps send, keeps it.
	MeetingLink *string `json:"meetingLink"`
	// Address is where all sessions in person take place, "" without one. It is
	// often someone's home, so it is as private as MeetingLink, and kept like it.
	Address *string `json:"address"`
}

// Window is one stretch of a weekday, in minutes since midnight in the coach's
// time zone. 1440 is the midnight that ends the day.
type Window struct {
	Day         string `json:"day"`
	StartMinute int    `json:"startMinute"`
	EndMinute   int    `json:"endMinute"`
}

// Slots is what a coachee can pick from. StartsAtEpochMs is empty when the
// coach has no hours, or no free time left.
type Slots struct {
	SessionMinutes  *int    `json:"sessionMinutes"`
	StartsAtEpochMs []int64 `json:"startsAtEpochMs"`
}

// Times is a coach's own view of Slots, with the ones they closed.
type Times struct {
	SessionMinutes *int   `json:"sessionMinutes"`
	Times          []Time `json:"times"`
}

// Time is one session a coach could have. Booked ones aren't among them.
type Time struct {
	StartsAtEpochMs int64 `json:"startsAtEpochMs"`
	// Closed is true when the coach doesn't want to be booked at that time.
	Closed bool `json:"closed"`
}

// Booking is one session as both sides see it.
type Booking struct {
	ID              string  `json:"id"`
	ThreadID        string  `json:"threadId"`
	CoachID         string  `json:"coachId"`
	CoachName       string  `json:"coachName"`
	CoachPhotoURL   *string `json:"coachPhotoUrl"`
	CoacheeName     string  `json:"coacheeName"`
	CoacheePhotoURL *string `json:"coacheePhotoUrl"`
	StartsAtEpochMs int64   `json:"startsAtEpochMs"`
	EndsAtEpochMs   int64   `json:"endsAtEpochMs"`
	DeliveryMode    string  `json:"deliveryMode"` // REMOTE | IN_PERSON
	Location        string  `json:"location"`     // the coach's, "" for a remote session
	Price           int     `json:"price"`
	Note            string  `json:"note"`
	Status          string  `json:"status"` // CONFIRMED | CANCELLED
	// CancelledByCoach is null unless Status is CANCELLED.
	CancelledByCoach *bool `json:"cancelledByCoach"`
	// Upcoming is false once the session is over or was cancelled.
	Upcoming bool `json:"upcoming"`
	// AccountDeleted is true once the other person deleted their account.
	AccountDeleted bool `json:"accountDeleted"`
	// MeetingLink is where to join an upcoming online session, "" if the coach
	// hasn't given one and for every other session.
	MeetingLink string `json:"meetingLink"`
	// Address is where to go for an upcoming session in person, "" if the coach
	// hasn't given one and for every other session.
	Address string `json:"address"`
	// Paid is what the coach noted. Both sides see it.
	Paid bool `json:"paid"`
	// Prepaid is true if it used up one of the sessions the learner had paid for in advance.
	Prepaid bool `json:"prepaid"`
	// Summary is what the coach wrote for the learner after the session, "" if nothing.
	Summary string `json:"summary"`
}

// Summary is what the coach wrote after one of a pair's sessions.
type Summary struct {
	BookingID       string `json:"bookingId"`
	StartsAtEpochMs int64  `json:"startsAtEpochMs"`
	Summary         string `json:"summary"`
}

// Earnings adds up the sessions of a coach that took place.
type Earnings struct {
	UnpaidSessions int64 `json:"unpaidSessions"`
	UnpaidAmount   int64 `json:"unpaidAmount"`
	// The month is the current one, in the time zone of the coach's hours.
	MonthSessions int64 `json:"monthSessions"`
	MonthAmount   int64 `json:"monthAmount"`
}

// Progress is what someone has achieved, as a coach or as a learner. Only
// sessions that took place count.
type Progress struct {
	Sessions int64 `json:"sessions"`
	Minutes  int64 `json:"minutes"`
	// People are the learners of a coach, or the coaches of a learner.
	People int64 `json:"people"`
	// WeeksInARow goes on through the current week, also while HadSessionThisWeek is false.
	WeeksInARow        int64 `json:"weeksInARow"`
	HadSessionThisWeek bool  `json:"hadSessionThisWeek"`
}

func toBooking(b sqlcgen.BookingDetail, refs storage.Refs) Booking {
	location := ""
	if b.DeliveryMode == inPerson {
		location = b.CoachLocation
	}
	return Booking{
		ID: b.ID.String(), ThreadID: b.ThreadID.String(),
		CoachID: b.CoachUserID.String(), CoachName: b.CoachName, CoachPhotoURL: refs.OptionalURL(b.CoachPhotoRef),
		CoacheeName: b.CoacheeName, CoacheePhotoURL: refs.OptionalURL(b.CoacheePhotoRef),
		StartsAtEpochMs: b.StartsAt.Time.UnixMilli(), EndsAtEpochMs: b.EndsAt.Time.UnixMilli(),
		DeliveryMode: b.DeliveryMode, Location: location, Price: int(b.Price), Note: b.Note,
		Status: b.Status, CancelledByCoach: b.CancelledByCoach, Upcoming: b.Upcoming, AccountDeleted: b.AccountDeleted,
		MeetingLink: b.MeetingLink, Address: b.Address, Paid: b.Paid, Prepaid: b.Prepaid, Summary: b.Summary,
	}
}

const (
	remote   = "REMOTE"
	inPerson = "IN_PERSON"

	cancelled = "CANCELLED"
)

const (
	minutesPerDay  = 24 * 60
	maxDaysOff     = 100
	maxMeetingLink = 500
	maxAddress     = 300
)

var sessionLengths = []int{30, 45, 60, 90}

func validateTimeZone(name string) error {
	if name == "" || name == "Local" {
		return apierror.Validation("timeZone is required")
	}
	if _, err := time.LoadLocation(name); err != nil {
		return apierror.Validation("timeZone is not a known time zone")
	}
	return nil
}

// validateHours checks what a coach sent, and puts the windows and days in order.
func validateHours(h *Hours) error {
	if h.TimeZone == nil {
		return apierror.Validation("timeZone is required")
	}
	if err := validateTimeZone(*h.TimeZone); err != nil {
		return err
	}
	if h.SessionMinutes == nil || !slices.Contains(sessionLengths, *h.SessionMinutes) {
		return apierror.Validation("sessionMinutes must be 30, 45, 60 or 90")
	}
	for _, w := range h.Windows {
		if _, ok := weekdays[w.Day]; !ok {
			return apierror.Validation(fmt.Sprintf("windows has invalid day %q", w.Day))
		}
		if w.StartMinute < 0 || w.EndMinute > minutesPerDay || w.StartMinute >= w.EndMinute {
			return apierror.Validation("each window must start before it ends, within one day")
		}
		if w.EndMinute-w.StartMinute < *h.SessionMinutes {
			return apierror.Validation("each window must be long enough for one session")
		}
	}
	slices.SortFunc(h.Windows, func(a, b Window) int {
		if a.Day != b.Day {
			return strings.Compare(a.Day, b.Day)
		}
		return a.StartMinute - b.StartMinute
	})
	for i := 1; i < len(h.Windows); i++ {
		if prev, w := h.Windows[i-1], h.Windows[i]; prev.Day == w.Day && w.StartMinute < prev.EndMinute {
			return apierror.Validation("windows on the same day must not overlap")
		}
	}
	if h.MeetingLink != nil {
		*h.MeetingLink = strings.TrimSpace(*h.MeetingLink)
	}
	if err := validateMeetingLink(h); err != nil {
		return err
	}
	if err := validateAddress(h); err != nil {
		return err
	}
	return validateDaysOff(h)
}

// validateAddress also puts it on one line, as maps apps search for it.
func validateAddress(h *Hours) error {
	if h.Address == nil {
		return nil
	}
	*h.Address = strings.Join(strings.Fields(*h.Address), " ")
	if utf8.RuneCountInString(*h.Address) > maxAddress {
		return apierror.Validation(fmt.Sprintf("address can have up to %d characters", maxAddress))
	}
	return nil
}

// validateMeetingLink accepts any https address, because coaches use different
// services. Others get to tap it, so nothing else that could be a link is.
func validateMeetingLink(h *Hours) error {
	if h.MeetingLink == nil || *h.MeetingLink == "" {
		return nil
	}
	if len(*h.MeetingLink) > maxMeetingLink {
		return apierror.Validation(fmt.Sprintf("meetingLink can have up to %d characters", maxMeetingLink))
	}
	link, err := url.Parse(*h.MeetingLink)
	if err != nil || link.Scheme != "https" || link.User != nil || !strings.Contains(link.Hostname(), ".") || strings.ContainsAny(*h.MeetingLink, " \t\n\r") {
		return apierror.Validation("meetingLink must be a link that starts with https://")
	}
	return nil
}

func validateDaysOff(h *Hours) error {
	slices.Sort(h.DaysOff)
	h.DaysOff = slices.Compact(h.DaysOff)
	if len(h.DaysOff) > maxDaysOff {
		return apierror.Validation(fmt.Sprintf("daysOff can have up to %d dates", maxDaysOff))
	}
	for _, day := range h.DaysOff {
		// Postgres has no year 0.
		if date, err := time.Parse(time.DateOnly, day); err != nil || date.Year() < 2000 {
			return apierror.Validation(fmt.Sprintf("daysOff has invalid date %q", day))
		}
	}
	return nil
}

// DayOff says how many sessions a coach's new day off cancelled.
type DayOff struct {
	CancelledSessions int `json:"cancelledSessions"`
}
