package booking

import (
	"slices"
	"time"
)

const (
	// bookingDays is how far ahead a session can be booked on its own.
	bookingDays = 14
	// laterWeeks is for how many weeks after a session the same time can be booked along with it.
	laterWeeks = 4
	// maxBookingDays is how far ahead a session can be when it is booked along with an earlier one.
	maxBookingDays = bookingDays + 7*laterWeeks
	// minNotice is the shortest warning a coach gets before a session.
	minNotice = time.Hour
	// suggestionStep is what the start of a time outside the coach's hours is a multiple of.
	suggestionStep = 5 * time.Minute
)

// window is one stretch of a weekday during which a coach can be booked, in
// minutes since midnight in the coach's time zone.
type window struct {
	day        time.Weekday
	start, end int
}

type interval struct{ start, end time.Time }

func (i interval) overlaps(o interval) bool {
	return i.start.Before(o.end) && o.start.Before(i.end)
}

// freeSlots lists the start of every session that can be booked now, soonest
// first, over that many days from today on. Windows are cut into back-to-back sessions of the given length, and
// the ones that overlap taken or are on a day off are left out.
func freeSlots(now time.Time, loc *time.Location, length time.Duration, windows []window, daysOff []string, taken []interval, days int) []time.Time {
	slots := []time.Time{}
	earliest := now.Add(minNotice)
	year, month, day := now.In(loc).Date()
	step := int(length / time.Minute)
	for d := range days {
		date := time.Date(year, month, day+d, 0, 0, 0, 0, loc)
		if slices.Contains(daysOff, date.Format(time.DateOnly)) {
			continue
		}
		for _, w := range windows {
			if w.day != date.Weekday() {
				continue
			}
			for m := w.start; m+step <= w.end; m += step {
				// Built from the wall clock, not by adding to midnight, so the
				// hour is right on days when the clocks change.
				start := time.Date(date.Year(), date.Month(), date.Day(), 0, m, 0, 0, loc)
				slot := interval{start, start.Add(length)}
				if start.Before(earliest) || slices.ContainsFunc(taken, slot.overlaps) {
					continue
				}
				slots = append(slots, start)
			}
		}
	}
	slices.SortFunc(slots, time.Time.Compare)
	return slots
}

// canSuggest reports whether the coach could teach at start, also outside their
// hours. A day off or a time they closed is theirs, even if they suggested it before.
func (s *schedule) canSuggest(start time.Time) bool {
	return !start.Before(time.Now().Add(minNotice)) &&
		daysAhead(start, s.loc) < bookingDays &&
		!slices.Contains(s.daysOff, start.In(s.loc).Format(time.DateOnly)) &&
		!slices.ContainsFunc(s.busy, interval{start, start.Add(s.length)}.overlaps)
}

// daysAhead is how many dates t is after today in loc.
func daysAhead(t time.Time, loc *time.Location) int {
	date := func(t time.Time) time.Time {
		year, month, day := t.In(loc).Date()
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	}
	return int(date(t).Sub(date(time.Now())) / (24 * time.Hour))
}

var weekdays = map[string]time.Weekday{
	"MONDAY": time.Monday, "TUESDAY": time.Tuesday, "WEDNESDAY": time.Wednesday, "THURSDAY": time.Thursday,
	"FRIDAY": time.Friday, "SATURDAY": time.Saturday, "SUNDAY": time.Sunday,
}

// sessionTime is how a session's time reads in a chat message, e.g.
// "Mon 28 Dec, 8:00 AM IST". It names the zone because the two people reading
// it may not share one.
func sessionTime(start time.Time, loc *time.Location) string {
	return start.In(loc).Format("Mon 2 Jan, 3:04 PM MST")
}
