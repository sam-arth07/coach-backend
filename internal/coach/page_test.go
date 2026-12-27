package coach

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// A server error must not read as if the coach had left.
func TestPageForAFailureAsksToTryAgain(t *testing.T) {
	var b strings.Builder
	if err := pageTemplate.Execute(&b, page{Failed: true}); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); !strings.Contains(got, "try again") || strings.Contains(got, "may have left") {
		t.Errorf("page = %s", got)
	}
}

func TestPageGroupsFreeTimesByDay(t *testing.T) {
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 12, day, hour, minute, 0, 0, time.FixedZone("IST", 19800))
	}
	var p page
	p.addTimes([]time.Time{at(28, 7, 0), at(28, 8, 30), at(28, 12, 0), at(28, 17, 0), at(29, 0, 0), at(30, 9, 0), at(31, 9, 0), at(32, 9, 0)})
	want := []freeDay{{"Mon 28 Dec", "7, 8:30 AM, 12, 5 PM"}, {"Tue 29 Dec", "12 AM"}, {"Wed 30 Dec", "9 AM"}, {"Thu 31 Dec", "9 AM"}}
	if !slices.Equal(p.Days, want) || p.TimeZone != "IST" {
		t.Errorf("days = %v %s, want %v", p.Days, p.TimeZone, want)
	}
}
