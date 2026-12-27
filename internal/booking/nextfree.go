package booking

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"coach-backend/internal/platform/db/sqlcgen"
)

// NextFree is the first time a coach can be booked.
type NextFree struct {
	CoachID         string `json:"coachId"`
	StartsAtEpochMs int64  `json:"startsAtEpochMs"`
	// FreeAt are the parts of the week in which the coach has a free time, like
	// "WEEKDAY_EVENING". Only for a request that names a time zone.
	FreeAt []string `json:"freeAt,omitempty"`
}

// partOfWeek is when t is for someone who fits sessions around their work.
func partOfWeek(t time.Time) string {
	day := "WEEKDAY"
	if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
		day = "WEEKEND"
	}
	switch {
	case t.Hour() < 12:
		return day + "_MORNING"
	case t.Hour() < 17:
		return day + "_AFTERNOON"
	default:
		return day + "_EVENING"
	}
}

// The night is part of none. It comes up when a coach is in another time zone, and
// calling 2 AM a morning would send people to someone they can't meet.
const morningStartHour = 5

func partsOfWeek(slots []time.Time, loc *time.Location) []string {
	var parts []string
	for _, slot := range slots {
		local := slot.In(loc)
		if local.Hour() < morningStartHour {
			continue
		}
		if part := partOfWeek(local); !slices.Contains(parts, part) {
			parts = append(parts, part)
		}
	}
	return parts
}

// NextFreeTimes lists the first free time of every coach who is in the lists and
// has one. It reads the hours of all of them at once, not coach by coach. The parts
// of the week are in the zone of whoever asks, and left out if that is nil.
func (r *Repository) NextFreeTimes(ctx context.Context, askedFrom *time.Location) ([]NextFree, error) {
	coaches, err := r.q.ListBookableCoaches(ctx)
	if err != nil {
		return nil, fmt.Errorf("list bookable coaches: %w", err)
	}
	hours, err := r.q.ListAllBookingHours(ctx)
	if err != nil {
		return nil, fmt.Errorf("list booking hours: %w", err)
	}
	daysOff, err := r.q.ListAllDaysOff(ctx)
	if err != nil {
		return nil, fmt.Errorf("list days off: %w", err)
	}
	now := time.Now()
	busy, err := r.q.ListAllBusyTimes(ctx, sqlcgen.ListAllBusyTimesParams{
		FromTime: timestamp(now), ToTime: timestamp(now.AddDate(0, 0, bookingDays+1)),
	})
	if err != nil {
		return nil, fmt.Errorf("list busy times: %w", err)
	}

	windows := map[uuid.UUID][]window{}
	for _, h := range hours {
		windows[h.CoachUserID] = append(windows[h.CoachUserID], window{weekdays[h.DayOfWeek], int(h.StartMinute), int(h.EndMinute)})
	}
	off := map[uuid.UUID][]string{}
	for _, d := range daysOff {
		off[d.CoachUserID] = append(off[d.CoachUserID], d.Day)
	}
	taken := map[uuid.UUID][]interval{}
	for _, b := range busy {
		taken[b.CoachUserID] = append(taken[b.CoachUserID], interval{b.StartsAt.Time, b.EndsAt.Time})
	}

	out := []NextFree{}
	for _, c := range coaches {
		loc, err := time.LoadLocation(c.TimeZone)
		if err != nil {
			return nil, fmt.Errorf("load time zone: %w", err)
		}
		id := c.CoachUserID
		slots := freeSlots(now, loc, time.Duration(c.SessionMinutes)*time.Minute, windows[id], off[id], taken[id], bookingDays)
		if len(slots) > 0 {
			next := NextFree{CoachID: id.String(), StartsAtEpochMs: slots[0].UnixMilli()}
			if askedFrom != nil {
				next.FreeAt = partsOfWeek(slots, askedFrom)
			}
			out = append(out, next)
		}
	}
	return out, nil
}
