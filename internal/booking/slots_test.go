package booking

import (
	"slices"
	"testing"
	"time"
)

func mustLoad(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func starts(slots []time.Time, loc *time.Location) []string {
	out := make([]string, len(slots))
	for i, s := range slots {
		out[i] = s.In(loc).Format("Mon 2 15:04")
	}
	return out
}

func assertStarts(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("slots = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("slots = %v, want %v", got, want)
		}
	}
}

func TestFreeSlots(t *testing.T) {
	ist := mustLoad(t, "Asia/Kolkata")
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, time.December, day, hour, minute, 0, 0, ist)
	}
	monday := []window{{time.Monday, 7 * 60, 10*60 + 30}} // 28 Dec 2026 is a Monday, and so is 4 Jan

	t.Run("cuts windows into whole sessions for two weeks", func(t *testing.T) {
		got := freeSlots(at(25, 12, 0), ist, time.Hour, monday, nil, nil, bookingDays)
		assertStarts(t, starts(got, ist), "Mon 28 07:00", "Mon 28 08:00", "Mon 28 09:00", "Mon 4 07:00", "Mon 4 08:00", "Mon 4 09:00")
	})
	t.Run("leaves out days off", func(t *testing.T) {
		got := freeSlots(at(25, 12, 0), ist, time.Hour, monday, []string{"2026-12-28"}, nil, bookingDays)
		assertStarts(t, starts(got, ist), "Mon 4 07:00", "Mon 4 08:00", "Mon 4 09:00")
	})
	t.Run("leaves out taken times but not the ones next to them", func(t *testing.T) {
		got := freeSlots(at(25, 12, 0), ist, time.Hour, monday, nil, []interval{{at(28, 8, 0), at(28, 9, 0)}}, bookingDays)
		assertStarts(t, starts(got, ist)[:2], "Mon 28 07:00", "Mon 28 09:00")
	})
	t.Run("gives the coach an hour's notice", func(t *testing.T) {
		got := freeSlots(at(28, 7, 0), ist, time.Hour, monday, nil, nil, bookingDays)
		assertStarts(t, starts(got, ist)[:2], "Mon 28 08:00", "Mon 28 09:00")
	})
	t.Run("uses the coach's day, not UTC's", func(t *testing.T) {
		// Still Sunday in UTC.
		got := freeSlots(at(28, 1, 0).UTC(), ist, time.Hour, monday, nil, nil, bookingDays)
		assertStarts(t, starts(got, ist)[:1], "Mon 28 07:00")
	})
	t.Run("keeps the hour when the clocks change", func(t *testing.T) {
		london := mustLoad(t, "Europe/London") // moves forward on Sunday 29 March 2026
		now := time.Date(2026, time.March, 27, 12, 0, 0, 0, london)
		got := freeSlots(now, london, time.Hour, []window{{time.Saturday, 540, 600}, {time.Sunday, 540, 600}}, nil, nil, bookingDays)
		assertStarts(t, starts(got, london)[:2], "Sat 28 09:00", "Sun 29 09:00")
	})
}

func TestValidateHours(t *testing.T) {
	zone, hour := "Asia/Kolkata", 60
	hours := func(windows ...Window) Hours { return Hours{TimeZone: &zone, SessionMinutes: &hour, Windows: windows} }
	badZone, badLength := "Mars/Base", 50

	valid := hours(Window{"MONDAY", 1080, 1440}, Window{"MONDAY", 420, 480}, Window{"FRIDAY", 480, 540}, Window{"MONDAY", 480, 540})
	if err := validateHours(&valid); err != nil {
		t.Errorf("valid hours were refused: %v", err)
	}
	for name, h := range map[string]Hours{
		"no zone":       {SessionMinutes: &hour},
		"unknown zone":  {TimeZone: &badZone, SessionMinutes: &hour},
		"odd length":    {TimeZone: &zone, SessionMinutes: &badLength},
		"unknown day":   hours(Window{"FUNDAY", 420, 540}),
		"backwards":     hours(Window{"MONDAY", 540, 420}),
		"past midnight": hours(Window{"MONDAY", 1380, 1500}),
		"too short":     hours(Window{"MONDAY", 420, 450}),
		"overlapping":   hours(Window{"MONDAY", 420, 540}, Window{"MONDAY", 480, 600}),
	} {
		if err := validateHours(&h); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestPartsOfWeek(t *testing.T) {
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	at := func(day, hour int) time.Time { return time.Date(2026, 12, day, hour, 0, 0, 0, kolkata).UTC() }
	// The 26th is a Saturday.
	got := partsOfWeek([]time.Time{at(25, 11), at(25, 10), at(25, 12), at(25, 17), at(26, 0), at(27, 23), at(28, 16)}, kolkata)
	want := []string{"WEEKDAY_MORNING", "WEEKDAY_AFTERNOON", "WEEKDAY_EVENING", "WEEKEND_MORNING", "WEEKEND_EVENING"}
	if !slices.Equal(got, want) {
		t.Errorf("parts = %v, want %v", got, want)
	}
}
