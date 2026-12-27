package apitest

import (
	"context"
	"net/http"
	"testing"
	"time"

	"coach-backend/internal/booking"
	"coach-backend/internal/coach"
)

func TestProgressCountsWhatTookPlace(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	progress := func(u *user, as string) (p booking.Progress) {
		a.do(u, "GET", "/me/progress?as="+as+"&timeZone=Asia/Kolkata", nil, http.StatusOK, &p)
		return p
	}
	want := func(u *user, as string, want booking.Progress) {
		t.Helper()
		if got := progress(u, as); got != want {
			t.Fatalf("progress as %s = %+v, want %+v", as, got, want)
		}
	}
	want(learner, "coachee", booking.Progress{})
	want(c, "coach", booking.Progress{})

	free := a.slots(c)
	move := func(id string, startsAt time.Time, length time.Duration) {
		t.Helper()
		if _, err := a.pool.Exec(context.Background(),
			`UPDATE bookings SET starts_at = $2, ends_at = $3 WHERE id = $1`, id, startsAt, startsAt.Add(length)); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().In(loc)
	monday := time.Date(now.Year(), now.Month(), now.Day()-(int(now.Weekday())+6)%7, 0, 0, 0, 0, loc)
	// Two in the morning on a Monday is still the week before in UTC.
	weeksAgo := func(n int) time.Time { return monday.AddDate(0, 0, -7*n).Add(2 * time.Hour) }

	// Upcoming and cancelled ones don't count.
	off, ahead := a.book(learner, c, free[0]), a.book(learner, c, free[1])
	a.do(learner, "POST", "/bookings/"+off.ID+"/cancel", nil, http.StatusOK, nil)
	move(off.ID, weeksAgo(4), time.Hour)
	want(learner, "coachee", booking.Progress{})

	for i, n := range []int{5, 3, 2} {
		move(a.book(learner, c, free[2+i]).ID, weeksAgo(n), 45*time.Minute)
	}
	want(learner, "coachee", booking.Progress{Sessions: 3, Minutes: 135, People: 1})

	move(a.book(learner, c, free[5]).ID, weeksAgo(1), time.Hour)
	want(learner, "coachee", booking.Progress{Sessions: 4, Minutes: 195, People: 1, WeeksInARow: 3})

	move(ahead.ID, time.Now().Add(-time.Second), time.Millisecond)
	want(learner, "coachee", booking.Progress{Sessions: 5, Minutes: 195, People: 1, WeeksInARow: 4, HadSessionThisWeek: true})

	// Someone else's session is the coach's too, but not this learner's.
	other := a.newLearner("Meera")
	move(a.book(other, c, free[6]).ID, weeksAgo(1).Add(3*time.Hour), time.Hour)
	want(c, "coach", booking.Progress{Sessions: 6, Minutes: 255, People: 2, WeeksInARow: 4, HadSessionThisWeek: true})
	want(other, "coachee", booking.Progress{Sessions: 1, Minutes: 60, People: 1, WeeksInARow: 1})

	// Anyone looking for a coach sees the same count.
	var page coach.Coach
	a.do(nil, "GET", "/coaches/"+c.id.String(), nil, http.StatusOK, &page)
	if page.SessionsDone != 6 || page.PeopleCoached != 2 {
		t.Fatalf("coach page counts %d sessions with %d people, want 6 with 2", page.SessionsDone, page.PeopleCoached)
	}

	a.do(learner, "GET", "/me/progress?as=coach&timeZone=UTC", nil, http.StatusForbidden, nil)
	for _, query := range []string{"", "?as=coachee", "?as=coachee&timeZone=Local", "?as=coachee&timeZone=Mars/Base", "?as=both&timeZone=UTC"} {
		a.do(learner, "GET", "/me/progress"+query, nil, http.StatusUnprocessableEntity, nil)
	}
}
