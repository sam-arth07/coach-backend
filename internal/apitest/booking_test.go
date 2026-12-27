package apitest

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"coach-backend/internal/booking"
	"coach-backend/internal/coach"
	"coach-backend/internal/messaging"
)

func hoursBody(days ...string) obj {
	windows := []obj{}
	for _, day := range days {
		windows = append(windows, obj{"day": day, "startMinute": 420, "endMinute": 660})
	}
	return obj{"timeZone": "Asia/Kolkata", "sessionMinutes": 60, "windows": windows}
}

// newBookableCoach is free 7 to 11 every day, so every test finds free times
// whatever day it runs on.
func (a *api) newBookableCoach() *user {
	a.t.Helper()
	c := a.newCoach()
	a.do(c, "PUT", "/me/booking-hours", hoursBody("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY"), http.StatusOK, nil)
	return c
}

func (a *api) slots(c *user) []int64 {
	a.t.Helper()
	var s booking.Slots
	a.do(nil, "GET", "/coaches/"+c.id.String()+"/slots", nil, http.StatusOK, &s)
	return s.StartsAtEpochMs
}

func bookingBody(c *user, startsAt int64) obj {
	return obj{"coachId": c.id, "startsAtEpochMs": startsAt, "deliveryMode": "REMOTE", "note": "Complete beginner"}
}

func (a *api) book(learner, c *user, startsAt int64) (b booking.Booking) {
	a.t.Helper()
	a.do(learner, "POST", "/bookings", bookingBody(c, startsAt), http.StatusCreated, &b)
	return b
}

func (a *api) bookings(u *user, as, when string) []booking.Booking {
	a.t.Helper()
	var p page[booking.Booking]
	a.do(u, "GET", "/me/bookings?as="+as+"&when="+when, nil, http.StatusOK, &p)
	if p.Total != len(p.Items) {
		a.t.Fatalf("bookings total = %d, but %d items", p.Total, len(p.Items))
	}
	return p.Items
}

// startInPast moves a booking to an hour that has just begun.
func (a *api) startInPast(id string) {
	a.t.Helper()
	if _, err := a.pool.Exec(context.Background(),
		`UPDATE bookings SET starts_at = now() - interval '1 minute', ends_at = now() + interval '59 minutes' WHERE id = $1`, id); err != nil {
		a.t.Fatal(err)
	}
}

func (a *api) wantCode(u *user, method, path string, body any, status int, code string) {
	a.t.Helper()
	var e struct{ Code string }
	a.do(u, method, path, body, status, &e)
	if e.Code != code {
		a.t.Errorf("%s %s: code = %q, want %q", method, path, e.Code, code)
	}
}

func TestCoachSetsBookingHours(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()
	var h booking.Hours
	a.do(c, "GET", "/me/booking-hours", nil, http.StatusOK, &h)
	if h.TimeZone != nil || h.SessionMinutes != nil || h.Windows == nil || len(h.Windows) != 0 {
		t.Fatalf("hours before setting any = %+v", h)
	}
	if got := a.slots(c); len(got) != 0 {
		t.Fatalf("coach without hours has free times: %v", got)
	}

	a.do(c, "PUT", "/me/booking-hours", hoursBody("TUESDAY", "FRIDAY"), http.StatusOK, &h)
	if len(h.Windows) != 2 || *h.TimeZone != "Asia/Kolkata" || *h.SessionMinutes != 60 {
		t.Fatalf("saved hours = %+v", h)
	}
	// Two weeks hold each weekday twice, with four sessions a day. A window that
	// is today may have started.
	if got := a.slots(c); len(got) < 12 || len(got) > 16 || !slices.IsSorted(got) {
		t.Fatalf("got %d free times, want about 16 in order", len(got))
	}
	var shown coach.Coach
	a.do(nil, "GET", "/coaches/"+c.id.String(), nil, http.StatusOK, &shown)
	slices.Sort(shown.SessionDays)
	if !slices.Equal(shown.SessionDays, []string{"FRIDAY", "TUESDAY"}) {
		t.Errorf("days on the profile = %v, want the ones that can be booked", shown.SessionDays)
	}

	// An app that loaded the profile earlier still sends the old days.
	stale := profileBody()
	stale["sessionDays"] = []string{"MONDAY"}
	a.do(c, "PUT", "/me/coach-profile", stale, http.StatusOK, &shown)
	if slices.Sort(shown.SessionDays); !slices.Equal(shown.SessionDays, []string{"FRIDAY", "TUESDAY"}) {
		t.Errorf("days after saving the profile = %v, want the ones that can be booked", shown.SessionDays)
	}

	a.do(c, "PUT", "/me/booking-hours", hoursBody(), http.StatusOK, nil)
	if got := a.slots(c); len(got) != 0 {
		t.Errorf("free times after clearing the hours: %v", got)
	}
	a.do(a.newLearner("Ravi"), "PUT", "/me/booking-hours", hoursBody("MONDAY"), http.StatusForbidden, nil)
	a.do(nil, "GET", "/coaches/"+uuid.NewString()+"/slots", nil, http.StatusNotFound, nil)
}

func TestCoachTakesDaysOff(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	date := func(ms int64) string { return time.UnixMilli(ms).In(loc).Format(time.DateOnly) }
	before := a.slots(c)
	taken := before[len(before)-1]
	away := date(taken)
	session := a.book(learner, c, before[len(before)-2])
	yesterday := time.Now().In(loc).AddDate(0, 0, -1).Format(time.DateOnly)

	body := hoursBody("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY")
	body["daysOff"] = []string{away, yesterday, away}
	var h booking.Hours
	a.do(c, "PUT", "/me/booking-hours", body, http.StatusOK, &h)
	if !slices.Equal(h.DaysOff, []string{away}) {
		t.Fatalf("days off = %v, want only %s", h.DaysOff, away)
	}
	if got := a.slots(c); len(got) == 0 || slices.ContainsFunc(got, func(ms int64) bool { return date(ms) == away }) {
		t.Errorf("free times = %v, want some, and none on %s", got, away)
	}
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, taken), http.StatusConflict, "SLOT_TAKEN")
	if got := a.bookings(learner, "coachee", "upcoming"); len(got) != 1 || got[0].ID != session.ID {
		t.Errorf("sessions = %+v, want the booked one to stay", got)
	}

	// An app from before days off saves hours without them.
	delete(body, "daysOff")
	a.do(c, "PUT", "/me/booking-hours", body, http.StatusOK, &h)
	if !slices.Equal(h.DaysOff, []string{away}) {
		t.Errorf("days off after an older app saved = %v, want %s", h.DaysOff, away)
	}
	body["daysOff"] = []string{}
	h = booking.Hours{}
	a.do(c, "PUT", "/me/booking-hours", body, http.StatusOK, &h)
	if h.DaysOff == nil || len(h.DaysOff) != 0 || !slices.Contains(a.slots(c), taken) {
		t.Errorf("days off = %#v, want none, and %d free again", h.DaysOff, taken)
	}
	for _, bad := range []string{"tomorrow", "0000-01-01"} {
		body["daysOff"] = []string{bad}
		a.do(c, "PUT", "/me/booking-hours", body, http.StatusUnprocessableEntity, nil)
	}
}

func (a *api) sessionTimes(c *user) booking.Times {
	a.t.Helper()
	var got booking.Times
	a.do(c, "GET", "/me/session-times", nil, http.StatusOK, &got)
	return got
}

func TestNextFreeTimesNameThePartsOfTheWeek(t *testing.T) {
	a := newAPI(t)
	a.newBookableCoach()
	list := func(query string) (list []booking.NextFree) {
		a.do(nil, "GET", "/coaches/next-free"+query, nil, http.StatusOK, &list)
		return list
	}
	parts := list("?timeZone=Asia/Kolkata")[0].FreeAt
	slices.Sort(parts)
	if want := []string{"WEEKDAY_MORNING", "WEEKEND_MORNING"}; !slices.Equal(parts, want) {
		t.Errorf("free at = %v, want %v", parts, want)
	}
	if got := list("")[0].FreeAt; got != nil {
		t.Errorf("free at = %v without a time zone", got)
	}
	a.wantCode(nil, "GET", "/coaches/next-free?timeZone=Mars", nil, http.StatusUnprocessableEntity, "VALIDATION_ERROR")
}

func TestNextFreeTimeOfEachCoach(t *testing.T) {
	a := newAPI(t)
	c, other, learner := a.newBookableCoach(), a.newBookableCoach(), a.newLearner("Ravi")
	a.newCoach() // without hours
	want := func(coaches ...*user) {
		t.Helper()
		var list []booking.NextFree
		a.do(nil, "GET", "/coaches/next-free", nil, http.StatusOK, &list)
		got := map[string]int64{}
		for _, n := range list {
			got[n.CoachID] = n.StartsAtEpochMs
		}
		for _, u := range coaches {
			if first := a.slots(u)[0]; got[u.id.String()] != first {
				t.Errorf("next free = %d, want the first slot %d", got[u.id.String()], first)
			}
		}
		if len(got) != len(coaches) {
			t.Errorf("%d coaches have a free time, want %d", len(got), len(coaches))
		}
	}
	want(c, other)

	// One of them gets busy: a session, a closed time, then the next two days off.
	a.book(learner, c, a.slots(c)[0])
	want(c, other)
	a.do(c, "PUT", fmt.Sprintf("/me/session-times/%d", a.slots(c)[0]), obj{"closed": true}, http.StatusOK, nil)
	want(c, other)
	hours := hoursBody("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY")
	hours["daysOff"] = []string{time.Now().AddDate(0, 0, 1).Format(time.DateOnly), time.Now().AddDate(0, 0, 2).Format(time.DateOnly)}
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)
	want(c, other)

	if _, err := a.pool.Exec(t.Context(), `UPDATE coach_profiles SET availability_set = false WHERE user_id = $1`, other.id); err != nil {
		t.Fatal(err)
	}
	want(c)
}

func TestCoachClosesASingleTime(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	booked, closed := free[len(free)-1], free[len(free)-2]
	a.book(learner, c, booked)
	path := fmt.Sprintf("/me/session-times/%d", closed)

	// Closing it twice is fine: the first answer may have got lost.
	for range 2 {
		var got booking.Times
		a.do(c, "PUT", path, obj{"closed": true}, http.StatusOK, &got)
		for _, s := range got.Times {
			if s.Closed != (s.StartsAtEpochMs == closed) || s.StartsAtEpochMs == booked {
				t.Fatalf("times have %+v, want only %d closed and the booked one gone", s, closed)
			}
		}
		if !slices.Contains(got.Times, booking.Time{StartsAtEpochMs: closed, Closed: true}) {
			t.Fatalf("the closed time %d isn't among the times", closed)
		}
	}
	if got := a.slots(c); slices.Contains(got, closed) || len(got) != len(free)-2 {
		t.Errorf("learners see %d times, want all but the booked and the closed one", len(got))
	}
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, closed), http.StatusConflict, "SLOT_TAKEN")
	a.wantCode(c, "PUT", fmt.Sprintf("/me/session-times/%d", booked), obj{"closed": true}, http.StatusConflict, "SLOT_TAKEN")

	// Shorter sessions: both halves of the closed hour stay closed. Opening one
	// opens the whole hour, which is what was closed.
	hours := hoursBody("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY")
	hours["sessionMinutes"] = 30
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)
	half := closed + 30*60_000
	if got := a.slots(c); slices.Contains(got, closed) || slices.Contains(got, half) {
		t.Error("part of the closed hour is free after the sessions got shorter")
	}
	a.do(c, "PUT", fmt.Sprintf("/me/session-times/%d", half), obj{"closed": false}, http.StatusOK, nil)
	if got := a.slots(c); !slices.Contains(got, half) {
		t.Error("an opened time isn't free")
	}
	if slices.ContainsFunc(a.sessionTimes(c).Times, func(s booking.Time) bool { return s.Closed }) {
		t.Error("something is still closed")
	}

	a.do(c, "PUT", path, obj{}, http.StatusUnprocessableEntity, nil)
	a.do(c, "PUT", "/me/session-times/soon", obj{"closed": true}, http.StatusUnprocessableEntity, nil)
	a.do(learner, "GET", "/me/session-times", nil, http.StatusForbidden, nil)
	for name, u := range map[string]*user{"hours": a.newCoach(), "a profile": a.newUser("COACH")} {
		if got := a.sessionTimes(u); got.Times == nil || len(got.Times) != 0 {
			t.Errorf("times of a coach without %s = %+v", name, got)
		}
	}
}

func TestBookingIsConfirmedRightAway(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	b := a.book(learner, c, free[0])
	if b.Status != "CONFIRMED" || !b.Upcoming || b.Price != 800 || b.CoachName != "Asha" || b.CoacheeName != "Ravi" || b.EndsAtEpochMs-b.StartsAtEpochMs != 3_600_000 {
		t.Fatalf("booking = %+v", b)
	}
	if got := a.slots(c); slices.Contains(got, free[0]) || len(got) != len(free)-1 {
		t.Error("a booked time is still free")
	}
	texts := a.messages(c, b.ThreadID)
	if len(texts) != 2 || !strings.HasPrefix(texts[0], "Session booked: ") || !strings.Contains(texts[0], "IST, online\nComplete beginner") ||
		!strings.HasPrefix(texts[1], "Session confirmed: ") || !strings.HasSuffix(texts[1], "IST, online") {
		t.Fatalf("messages = %q", texts)
	}
	// Nothing is left for the coach to answer, so their reply rate must not drop.
	var stats messaging.ThreadStats
	a.do(c, "GET", "/me/threads/stats", nil, http.StatusOK, &stats)
	if stats.ReplyRatePercent == nil || *stats.ReplyRatePercent != 100 {
		t.Errorf("stats after a booking = %+v, want 100%%", stats)
	}

	a.do(a.newLearner("Meera"), "GET", "/bookings/"+b.ID, nil, http.StatusForbidden, nil)
	for u, as := range map[*user]string{c: "coach", learner: "coachee"} {
		if got := a.bookings(u, as, "upcoming"); len(got) != 1 || got[0].ID != b.ID {
			t.Errorf("upcoming as %s = %+v", as, got)
		}
		if got := a.bookings(u, as, "past"); len(got) != 0 {
			t.Errorf("past as %s = %+v", as, got)
		}
	}
}

func TestCancellingFreesTheTimeAndSaysWhy(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	slot := a.slots(c)[0]
	b := a.book(learner, c, slot)
	for range 2 { // the second is a retry, which must not send a second message
		a.do(c, "POST", "/bookings/"+b.ID+"/cancel", obj{"reason": "I'm unwell"}, http.StatusOK, &b)
	}
	if b.Status != "CANCELLED" || b.Upcoming || b.CancelledByCoach == nil || !*b.CancelledByCoach {
		t.Fatalf("booking = %+v", b)
	}
	if texts := a.messages(learner, b.ThreadID); len(texts) != 3 || !strings.HasSuffix(texts[2], "\nI'm unwell") {
		t.Errorf("messages = %q", texts)
	}
	if got := a.bookings(learner, "coachee", "past"); len(got) != 1 {
		t.Errorf("past = %+v", got)
	}
	a.book(a.newLearner("Meera"), c, slot)
}

func TestCoachTakesADayOffAndCancelsItsSessions(t *testing.T) {
	a := newAPI(t)
	c, other := a.newBookableCoach(), a.newBookableCoach()
	ravi, meera := a.newLearner("Ravi"), a.newLearner("Meera")
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	dayOf := func(ms int64) string { return time.UnixMilli(ms).In(kolkata).Format(time.DateOnly) }
	// A day that has all its times left.
	day := time.Now().In(kolkata).AddDate(0, 0, 2).Format(time.DateOnly)
	var on, off []int64
	for _, slot := range a.slots(c) {
		if dayOf(slot) == day {
			on = append(on, slot)
		} else {
			off = append(off, slot)
		}
	}
	first, second := a.book(ravi, c, on[0]), a.book(meera, c, on[1])
	kept, elsewhere := a.book(ravi, c, off[len(off)-1]), a.book(ravi, other, on[2])

	path := "/me/days-off/" + day
	for i, want := range []int{2, 0} { // the second is a retry, which must not send a second message
		var got booking.DayOff
		a.do(c, "PUT", path, obj{"reason": "I'm unwell"}, http.StatusOK, &got)
		if got.CancelledSessions != want {
			t.Errorf("call %d cancelled %d sessions, want %d", i+1, got.CancelledSessions, want)
		}
	}
	status := func(u *user, id string) string {
		var b booking.Booking
		a.do(u, "GET", "/bookings/"+id, nil, http.StatusOK, &b)
		return b.Status
	}
	if got := []string{status(ravi, first.ID), status(meera, second.ID), status(ravi, kept.ID), status(ravi, elsewhere.ID)}; !slices.Equal(got, []string{"CANCELLED", "CANCELLED", "CONFIRMED", "CONFIRMED"}) {
		t.Errorf("status = %q", got)
	}
	if texts := a.messages(meera, second.ThreadID); len(texts) != 3 || !strings.HasSuffix(texts[2], "\nI'm unwell") {
		t.Errorf("messages = %q", texts)
	}
	if slices.ContainsFunc(a.slots(c), func(ms int64) bool { return dayOf(ms) == day }) {
		t.Error("the day can still be booked")
	}
	var hours booking.Hours
	a.do(c, "GET", "/me/booking-hours", nil, http.StatusOK, &hours)
	if !slices.Equal(hours.DaysOff, []string{day}) {
		t.Errorf("days off = %q", hours.DaysOff)
	}

	for _, bad := range []string{"tomorrow", "2020-01-01", "2199-01-01"} {
		a.do(c, "PUT", "/me/days-off/"+bad, nil, http.StatusUnprocessableEntity, nil)
	}
	a.do(ravi, "PUT", path, nil, http.StatusForbidden, nil)
	a.do(a.newCoach(), "PUT", path, nil, http.StatusNotFound, nil)
}

func TestNobodyGetsASessionOnADayTakenOffAtTheSameMoment(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	perDay := map[string][]int64{}
	for _, slot := range a.slots(c) {
		day := time.UnixMilli(slot).In(kolkata).Format(time.DateOnly)
		perDay[day] = append(perDay[day], slot)
	}
	learners := []*user{a.newLearner("Ravi"), a.newLearner("Meera"), a.newLearner("Zoya")}
	mover := a.newLearner("Asha")
	last := slices.Max(slices.Collect(maps.Keys(perDay)))
	moving := a.book(mover, c, perDay[last][0])
	for i := range 8 {
		day := time.Now().In(kolkata).AddDate(0, 0, 2+i).Format(time.DateOnly)
		var wg sync.WaitGroup
		for j, learner := range learners {
			wg.Go(func() { a.request(learner, "POST", "/bookings", bookingBody(c, perDay[day][j])) })
		}
		wg.Go(func() {
			a.request(mover, "POST", "/bookings/"+moving.ID+"/move", obj{"startsAtEpochMs": perDay[day][3]})
		})
		time.Sleep(time.Duration(i) * time.Millisecond)
		a.do(c, "PUT", "/me/days-off/"+day, nil, http.StatusOK, nil)
		wg.Wait()
		for _, b := range a.bookings(c, "coach", "upcoming") {
			if time.UnixMilli(b.StartsAtEpochMs).In(kolkata).Format(time.DateOnly) == day {
				t.Fatalf("round %d: %+v is on the day off", i, b)
			}
		}
	}
}

func TestDayOffLeavesASessionThatIsMovedAwayAtTheSameMoment(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	kolkata, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	slots := a.slots(c)
	to := slots[len(slots)-1]
	for i := range 8 {
		day := time.Now().In(kolkata).AddDate(0, 0, 2+i).Format(time.DateOnly)
		from := slots[slices.IndexFunc(slots, func(ms int64) bool {
			return time.UnixMilli(ms).In(kolkata).Format(time.DateOnly) == day
		})]
		b := a.book(learner, c, from)
		var moved int
		var wg sync.WaitGroup
		wg.Go(func() {
			moved = a.request(learner, "POST", "/bookings/"+b.ID+"/move", obj{"startsAtEpochMs": to}).Code
		})
		time.Sleep(time.Duration(i) * time.Millisecond)
		a.do(c, "PUT", "/me/days-off/"+day, nil, http.StatusOK, nil)
		wg.Wait()
		var after booking.Booking
		a.do(learner, "GET", "/bookings/"+b.ID, nil, http.StatusOK, &after)
		if (moved == http.StatusOK) != (after.Status == "CONFIRMED") {
			t.Fatalf("round %d: moving gave %d, but the session is %+v", i, moved, after)
		}
		if after.Status == "CONFIRMED" {
			a.do(learner, "POST", "/bookings/"+b.ID+"/cancel", nil, http.StatusOK, nil)
		}
	}
}

func TestLearnerMovesASession(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	slots := a.slots(c)
	from, to, taken := slots[0], slots[5], slots[6]
	b := a.book(learner, c, from)
	a.book(a.newLearner("Meera"), c, taken)
	path := "/bookings/" + b.ID + "/move"

	a.wantCode(learner, "POST", path, obj{"startsAtEpochMs": taken}, http.StatusConflict, "SLOT_TAKEN")
	a.wantCode(learner, "POST", path, obj{"startsAtEpochMs": to + 60_000}, http.StatusConflict, "SLOT_TAKEN")
	a.do(c, "POST", path, obj{"startsAtEpochMs": to}, http.StatusForbidden, nil)
	a.do(a.newLearner("Odd"), "POST", path, obj{"startsAtEpochMs": to}, http.StatusForbidden, nil)

	for range 2 { // the second is a retry, which must not send a second message
		var moved booking.Booking
		a.do(learner, "POST", path, obj{"startsAtEpochMs": to}, http.StatusOK, &moved)
		if moved.ID != b.ID || moved.StartsAtEpochMs != to || moved.EndsAtEpochMs-to != b.EndsAtEpochMs-from ||
			moved.Note != b.Note || moved.Price != b.Price || !moved.Upcoming {
			t.Fatalf("moved = %+v, was %+v", moved, b)
		}
	}
	if texts := a.messages(c, b.ThreadID); len(texts) != 3 || !strings.HasPrefix(texts[2], "Session moved: ") {
		t.Errorf("messages = %q", texts)
	}
	if free := a.slots(c); !slices.Contains(free, from) || slices.Contains(free, to) {
		t.Errorf("free times = %v, want %d back and %d gone", free, from, to)
	}

	a.do(c, "POST", "/bookings/"+b.ID+"/cancel", nil, http.StatusOK, nil)
	a.wantCode(learner, "POST", path, obj{"startsAtEpochMs": from}, http.StatusConflict, "SESSION_CHANGED")
	a.wantCode(learner, "POST", path, obj{"startsAtEpochMs": to}, http.StatusConflict, "SESSION_CHANGED")

	started := a.book(learner, c, from)
	a.startInPast(started.ID)
	a.wantCode(learner, "POST", "/bookings/"+started.ID+"/move", obj{"startsAtEpochMs": to}, http.StatusConflict, "SESSION_CHANGED")
}

func TestMovedSessionKeepsItsLength(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	from := a.slots(c)[0]
	b := a.book(learner, c, from)
	hours := hoursBody("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY")
	hours["sessionMinutes"] = 30
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)

	path := "/bookings/" + b.ID
	var free booking.Slots
	a.do(learner, "GET", path+"/slots", nil, http.StatusOK, &free)
	a.do(c, "GET", path+"/slots", nil, http.StatusForbidden, nil)
	if *free.SessionMinutes != 60 || len(free.StartsAtEpochMs) == 0 || slices.Contains(free.StartsAtEpochMs, from) {
		t.Fatalf("times to move to = %+v", free)
	}
	to := free.StartsAtEpochMs[0]
	var moved booking.Booking
	a.do(learner, "POST", path+"/move", obj{"startsAtEpochMs": to}, http.StatusOK, &moved)
	if moved.StartsAtEpochMs != to || moved.EndsAtEpochMs-to != b.EndsAtEpochMs-from {
		t.Errorf("moved = %+v, was %+v", moved, b)
	}
}

func TestCancelledSessionCantBeMovedToATimeThatIsGoneEither(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	slots := a.slots(c)
	b := a.book(learner, c, slots[0])
	a.do(c, "POST", "/bookings/"+b.ID+"/cancel", nil, http.StatusOK, nil)
	a.wantCode(learner, "POST", "/bookings/"+b.ID+"/move", obj{"startsAtEpochMs": slots[1] + 60_000}, http.StatusConflict, "SESSION_CHANGED")
	a.wantCode(learner, "GET", "/bookings/"+b.ID+"/slots", nil, http.StatusConflict, "SESSION_CHANGED")
}

func TestMovesAtTheSameMomentDontOverlap(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	slots := a.slots(c)
	const n = 5
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		learner := a.newLearner("Learner")
		b := a.book(learner, c, slots[i])
		wg.Go(func() {
			codes[i] = a.request(learner, "POST", "/bookings/"+b.ID+"/move", obj{"startsAtEpochMs": slots[n]}).Code
		})
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, append([]int{200}, slices.Repeat([]int{409}, n-1)...)) {
		t.Fatalf("status codes = %v, want one 200", codes)
	}
}

func TestOneTimeGoesToOneLearner(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	slot := a.slots(c)[0]
	const n = 8
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		learner := a.newLearner("Learner")
		wg.Go(func() { codes[i] = a.request(learner, "POST", "/bookings", bookingBody(c, slot)).Code })
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, append([]int{201}, slices.Repeat([]int{409}, n-1)...)) {
		t.Fatalf("status codes = %v, want one 201", codes)
	}
	if got := a.count("threads"); got != 1 {
		t.Errorf("%d conversations, want none for a refused booking", got)
	}
	a.wantCode(a.newLearner("Late"), "POST", "/bookings", bookingBody(c, slot), http.StatusConflict, "SLOT_TAKEN")
	a.wantCode(a.newLearner("Odd"), "POST", "/bookings", bookingBody(c, slot+60_000), http.StatusConflict, "SLOT_TAKEN")
}

func TestRepeatedBookingRequestBooksOnce(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	body := bookingBody(c, a.slots(c)[0])
	body["requestId"] = uuid.New()
	const n = 4
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { codes[i] = a.request(learner, "POST", "/bookings", body).Code })
	}
	wg.Wait()
	created := 0
	for _, code := range codes {
		if code == http.StatusCreated {
			created++
		} else if code != http.StatusOK {
			t.Errorf("status = %d", code)
		}
	}
	a.do(learner, "POST", "/bookings", body, http.StatusOK, nil)
	if created != 1 || a.count("bookings") != 1 || a.count("messages") != 2 {
		t.Errorf("codes %v, %d bookings, %d messages; want one booking with its two messages", codes, a.count("bookings"), a.count("messages"))
	}
}

func TestLearnerCannotFillTheWholeCalendar(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	first := a.book(learner, c, free[0])
	for _, slot := range free[1:5] {
		a.book(learner, c, slot)
	}
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, free[5]), http.StatusConflict, "TOO_MANY_SESSIONS")
	a.do(learner, "POST", "/bookings/"+first.ID+"/cancel", nil, http.StatusOK, nil)
	a.book(learner, c, free[5])
}

func TestSessionInProgressIsStillUpcoming(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	b := a.book(learner, c, a.slots(c)[0])
	a.startInPast(b.ID)
	if got := a.bookings(learner, "coachee", "upcoming"); len(got) != 1 {
		t.Errorf("upcoming = %+v", got)
	}
	a.wantCode(learner, "POST", "/bookings/"+b.ID+"/cancel", nil, http.StatusConflict, "SESSION_STARTED")
}

func TestPausedCoachTakesBookingsOnlyFromExistingLearners(t *testing.T) {
	a := newAPI(t)
	c, known := a.newBookableCoach(), a.newLearner("Ravi")
	a.newThread(known, c)
	paused := profileBody()
	paused["availabilitySet"] = false
	a.do(c, "PUT", "/me/coach-profile", paused, http.StatusOK, nil)
	free := a.slots(c)
	a.wantCode(a.newLearner("Meera"), "POST", "/bookings", bookingBody(c, free[0]), http.StatusConflict, "COACH_NOT_ACCEPTING")
	a.book(known, c, free[0])
}

func TestBookingNeedsAPlaceTheCoachOffers(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	body := bookingBody(c, free[0])
	body["deliveryMode"] = ""
	a.do(learner, "POST", "/bookings", body, http.StatusUnprocessableEntity, nil)
	body["deliveryMode"] = "IN_PERSON"
	var b booking.Booking
	a.do(learner, "POST", "/bookings", body, http.StatusCreated, &b)
	if b.Location != "Sector 57, Gurugram" {
		t.Errorf("location = %q", b.Location)
	}

	remote := profileBody()
	remote["deliveryMode"] = "REMOTE"
	a.do(c, "PUT", "/me/coach-profile", remote, http.StatusOK, nil)
	body["startsAtEpochMs"] = free[1]
	a.do(learner, "POST", "/bookings", body, http.StatusUnprocessableEntity, nil)
}

func TestCoachSuggestsATimeInTheChat(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	th := a.newThread(learner, c)
	path := "/threads/" + th.ID + "/messages"
	startsAt := a.slots(c)[3]

	suggestion := obj{"suggestedStartsAtEpochMs": startsAt, "requestId": uuid.NewString()}
	a.do(c, "POST", path, suggestion, http.StatusCreated, nil)

	msgs := a.messagesAfter(learner, th.ID, "")
	got := msgs[len(msgs)-1]
	if got.SuggestedStartsAtEpochMs == nil || *got.SuggestedStartsAtEpochMs != startsAt || !got.SenderIsCoach {
		t.Fatalf("learner sees %+v, want a suggestion for %d", got, startsAt)
	}
	if !strings.HasPrefix(got.Text, "How about ") || !strings.HasSuffix(got.Text, " IST?") {
		t.Errorf("text = %q", got.Text)
	}
	if msgs[0].SuggestedStartsAtEpochMs != nil {
		t.Errorf("a text suggests %d", *msgs[0].SuggestedStartsAtEpochMs)
	}

	// It is free until someone books it, and can't be suggested after that.
	a.book(learner, c, startsAt)
	a.wantCode(c, "POST", path, obj{"suggestedStartsAtEpochMs": startsAt}, http.StatusConflict, "SLOT_TAKEN")
	// A retry of the one that was sent is still answered with it.
	a.do(c, "POST", path, suggestion, http.StatusOK, nil)

	free := a.slots(c)[0]
	a.do(learner, "POST", path, obj{"suggestedStartsAtEpochMs": free}, http.StatusForbidden, nil)
	a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": free, "text": "Free then?"}, http.StatusUnprocessableEntity, nil)
	a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": free + 60_000}, http.StatusUnprocessableEntity, nil)
}

func TestCoachSuggestsATimeOutsideTheirHours(t *testing.T) {
	a := newAPI(t)
	c, learner, other := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Meera")
	th := a.newThread(learner, c)
	a.newThread(other, c)
	path := "/threads/" + th.ID + "/messages"
	suggested := func(u *user) []int64 {
		var s booking.Slots
		a.do(u, "GET", "/coaches/"+c.id.String()+"/suggested-slots", nil, http.StatusOK, &s)
		return s.StartsAtEpochMs
	}

	// Late in the evening, which no hours in these tests include.
	india, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	year, month, day := time.Now().In(india).Date()
	late := time.Date(year, month, day+3, 22, 15, 0, 0, india)
	startsAt := late.UnixMilli()
	if slices.Contains(a.slots(c), startsAt) {
		t.Fatal("the time is within the coach's hours")
	}
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, startsAt), http.StatusConflict, "SLOT_TAKEN")
	a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": startsAt}, http.StatusCreated, nil)
	a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": startsAt}, http.StatusCreated, nil)
	a.wantCode(c, "POST", path, obj{"suggestedStartsAtEpochMs": late.AddDate(0, 0, 14).UnixMilli()}, http.StatusConflict, "SLOT_TAKEN")

	// Only for the learner it was suggested to.
	if got := suggested(learner); !slices.Equal(got, []int64{startsAt}) {
		t.Errorf("suggested = %v, want %d", got, startsAt)
	}
	if got := suggested(other); len(got) != 0 {
		t.Errorf("someone else sees %v", got)
	}
	a.wantCode(other, "POST", "/bookings", bookingBody(c, startsAt), http.StatusConflict, "SLOT_TAKEN")

	// A day off takes it back.
	date := late.Format(time.DateOnly)
	hours := hoursBody("MONDAY")
	hours["daysOff"] = []string{date}
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)
	if got := suggested(learner); len(got) != 0 {
		t.Errorf("suggested on a day off = %v", got)
	}
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, startsAt), http.StatusConflict, "SLOT_TAKEN")
	a.wantCode(c, "POST", path, obj{"suggestedStartsAtEpochMs": startsAt}, http.StatusConflict, "SLOT_TAKEN")
	hours["daysOff"] = []string{}
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)

	b := a.book(learner, c, startsAt)
	if b.StartsAtEpochMs != startsAt {
		t.Errorf("booked = %+v", b)
	}
	if got := suggested(learner); len(got) != 0 {
		t.Errorf("suggested once it is booked = %v", got)
	}

	// A coach who cancels it can't make it, until they suggest it again.
	a.do(c, "POST", "/bookings/"+b.ID+"/cancel", obj{"reason": ""}, http.StatusOK, nil)
	if got := suggested(learner); len(got) != 0 {
		t.Errorf("suggested once the coach cancelled = %v", got)
	}
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, startsAt), http.StatusConflict, "SLOT_TAKEN")
	a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": startsAt}, http.StatusCreated, nil)
	again := a.book(learner, c, startsAt)
	a.do(learner, "POST", "/bookings/"+again.ID+"/cancel", obj{"reason": ""}, http.StatusOK, nil)
	if got := suggested(learner); !slices.Equal(got, []int64{startsAt}) {
		t.Errorf("suggested once the learner cancelled = %v", got)
	}

	// The coach can take it back, once.
	withdrawal := obj{"withdrawnStartsAtEpochMs": startsAt, "requestId": uuid.NewString()}
	a.do(learner, "POST", path, withdrawal, http.StatusForbidden, nil)
	a.do(c, "POST", path, obj{"withdrawnStartsAtEpochMs": startsAt, "text": "Sorry"}, http.StatusUnprocessableEntity, nil)
	a.do(c, "POST", path, withdrawal, http.StatusCreated, nil)
	a.do(c, "POST", path, withdrawal, http.StatusOK, nil)
	a.wantCode(c, "POST", path, obj{"withdrawnStartsAtEpochMs": startsAt}, http.StatusConflict, "NOT_SUGGESTED")
	msgs := a.messagesAfter(learner, th.ID, "")
	last := msgs[len(msgs)-1]
	if last.WithdrawnStartsAtEpochMs == nil || *last.WithdrawnStartsAtEpochMs != startsAt || !strings.HasSuffix(last.Text, " IST doesn't work for me after all.") {
		t.Errorf("learner sees %+v", last)
	}
	if got := suggested(learner); len(got) != 0 {
		t.Errorf("suggested once it was taken back = %v", got)
	}
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, startsAt), http.StatusConflict, "SLOT_TAKEN")
	a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": startsAt}, http.StatusCreated, nil)
	a.book(learner, c, startsAt)
	a.wantCode(c, "POST", path, obj{"withdrawnStartsAtEpochMs": startsAt}, http.StatusConflict, "NOT_SUGGESTED")

	// It can also be taken back while the learner couldn't book it anyway, and stays so after that.
	nextDay := time.Date(year, month, day+4, 22, 15, 0, 0, india)
	a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": nextDay.UnixMilli()}, http.StatusCreated, nil)
	dayOff := "/me/days-off/" + nextDay.Format(time.DateOnly)
	a.do(c, "PUT", dayOff, nil, http.StatusOK, nil)
	a.do(c, "POST", path, obj{"withdrawnStartsAtEpochMs": nextDay.UnixMilli()}, http.StatusCreated, nil)
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)
	if got := suggested(learner); len(got) != 0 {
		t.Errorf("suggested after the day off = %v", got)
	}
}

func TestATimeIsEitherBookedOrTakenBack(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	th := a.newThread(learner, c)
	path := "/threads/" + th.ID + "/messages"
	india, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	year, month, day := time.Now().In(india).Date()
	for i := range 8 {
		startsAt := time.Date(year, month, day+3+i, 22, 15, 0, 0, india).UnixMilli()
		a.do(c, "POST", path, obj{"suggestedStartsAtEpochMs": startsAt}, http.StatusCreated, nil)
		withdrawal := obj{"withdrawnStartsAtEpochMs": startsAt, "requestId": uuid.NewString()}
		var booked int
		var takenBack [2]int
		var wg sync.WaitGroup
		wg.Go(func() { booked = a.request(learner, "POST", "/bookings", bookingBody(c, startsAt)).Code })
		for j := range takenBack {
			wg.Go(func() { takenBack[j] = a.request(c, "POST", path, withdrawal).Code })
		}
		wg.Wait()
		if booked == http.StatusCreated {
			if takenBack != [2]int{http.StatusConflict, http.StatusConflict} {
				t.Errorf("round %d: booked, and taken back with %v", i, takenBack)
			}
			b := a.bookings(learner, "coachee", "upcoming")[0]
			a.do(learner, "POST", "/bookings/"+b.ID+"/cancel", obj{"reason": ""}, http.StatusOK, nil)
		} else if booked != http.StatusConflict || takenBack[0]+takenBack[1] != http.StatusCreated+http.StatusOK {
			t.Errorf("round %d: booking answered %d, taking back %v", i, booked, takenBack)
		}
	}
}

func TestOnlineSessionsHaveTheCoachesMeetingLink(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	online := a.book(learner, c, free[0])
	if online.MeetingLink != "" {
		t.Fatalf("link before the coach gave one = %q", online.MeetingLink)
	}
	atThePlace := bookingBody(c, free[1])
	atThePlace["deliveryMode"] = "IN_PERSON"
	var inPerson booking.Booking
	a.do(learner, "POST", "/bookings", atThePlace, http.StatusCreated, &inPerson)

	const link = "https://meet.google.com/abc-defg-hij"
	week := []string{"MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY"}
	hours := hoursBody(week...)
	for _, bad := range []string{"meet.google.com/abc", "http://meet.google.com/abc", "javascript:alert(1)", "https://", "https://me@evil.example/", "https://a.b/c d"} {
		hours["meetingLink"] = bad
		a.do(c, "PUT", "/me/booking-hours", hours, http.StatusUnprocessableEntity, nil)
	}
	hours["meetingLink"] = " " + link + "\n"
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)

	get := func(u *user, id string) (b booking.Booking) {
		a.do(u, "GET", "/bookings/"+id, nil, http.StatusOK, &b)
		return b
	}
	// It also counts for the session booked before.
	for _, u := range []*user{c, learner} {
		if got := get(u, online.ID).MeetingLink; got != link {
			t.Errorf("link of the online session = %q", got)
		}
	}
	if got := get(learner, inPerson.ID).MeetingLink; got != "" {
		t.Errorf("link of the session in person = %q", got)
	}

	// Older apps don't send it.
	var saved booking.Hours
	a.do(c, "PUT", "/me/booking-hours", hoursBody(week...), http.StatusOK, &saved)
	if saved.MeetingLink == nil || *saved.MeetingLink != link {
		t.Errorf("link after saving hours without one = %v", saved.MeetingLink)
	}

	// Someone whose session is off has no reason to join.
	a.do(learner, "POST", "/bookings/"+online.ID+"/cancel", obj{"reason": ""}, http.StatusOK, nil)
	if got := get(learner, online.ID).MeetingLink; got != "" {
		t.Errorf("link of the cancelled session = %q", got)
	}

	hours["meetingLink"] = ""
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, &saved)
	if saved.MeetingLink == nil || *saved.MeetingLink != "" {
		t.Errorf("link after removing it = %v", saved.MeetingLink)
	}
}

func TestSessionsInPersonHaveTheCoachesAddress(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	online := a.book(learner, c, free[0])
	atThePlace := bookingBody(c, free[1])
	atThePlace["deliveryMode"] = "IN_PERSON"
	var inPerson booking.Booking
	if a.do(learner, "POST", "/bookings", atThePlace, http.StatusCreated, &inPerson); inPerson.Address != "" {
		t.Fatalf("address before the coach gave one = %q", inPerson.Address)
	}

	const address = "12 MG Road, 2nd floor, Bengaluru"
	week := []string{"MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY"}
	hours := hoursBody(week...)
	hours["address"] = strings.Repeat("ü", 301)
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusUnprocessableEntity, nil)
	hours["address"] = " 12 MG Road,\n2nd floor, Bengaluru "
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)

	get := func(u *user, id string) (b booking.Booking) {
		a.do(u, "GET", "/bookings/"+id, nil, http.StatusOK, &b)
		return b
	}
	// It also counts for the session booked before.
	for _, u := range []*user{c, learner} {
		if got := get(u, inPerson.ID).Address; got != address {
			t.Errorf("address of the session in person = %q", got)
		}
	}
	if got := get(learner, online.ID).Address; got != "" {
		t.Errorf("address of the online session = %q", got)
	}

	// Older apps don't send it.
	var saved booking.Hours
	a.do(c, "PUT", "/me/booking-hours", hoursBody(week...), http.StatusOK, &saved)
	if saved.Address == nil || *saved.Address != address {
		t.Errorf("address after saving hours without one = %v", saved.Address)
	}

	// Someone whose session is off has no reason to go there.
	a.do(learner, "POST", "/bookings/"+inPerson.ID+"/cancel", obj{"reason": ""}, http.StatusOK, nil)
	if got := get(learner, inPerson.ID).Address; got != "" {
		t.Errorf("address of the cancelled session = %q", got)
	}

	hours["address"] = ""
	a.do(c, "PUT", "/me/booking-hours", hours, http.StatusOK, &saved)
	if saved.Address == nil || *saved.Address != "" {
		t.Errorf("address after removing it = %v", saved.Address)
	}
}

func TestCoachNotesWhatWasPaid(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	longAgo, justNow, ahead, off := a.book(learner, c, free[0]), a.book(learner, c, free[1]), a.book(learner, c, free[2]), a.book(learner, c, free[3])
	a.do(learner, "POST", "/bookings/"+off.ID+"/cancel", nil, http.StatusOK, nil)
	tookPlace := func(id, ago string) {
		if _, err := a.pool.Exec(context.Background(),
			`UPDATE bookings SET starts_at = now() - $2::interval - interval '1 second', ends_at = now() - $2::interval WHERE id = $1`, id, ago); err != nil {
			t.Fatal(err)
		}
	}
	tookPlace(longAgo.ID, "40 days")
	tookPlace(justNow.ID, "1 millisecond")

	earnings := func() (e booking.Earnings) {
		a.do(c, "GET", "/me/earnings", nil, http.StatusOK, &e)
		return e
	}
	if got, want := earnings(), (booking.Earnings{UnpaidSessions: 2, UnpaidAmount: 1600, MonthSessions: 1, MonthAmount: 800}); got != want {
		t.Fatalf("earnings = %+v, want %+v", got, want)
	}
	if got := a.bookings(c, "coach", "unpaid"); len(got) != 2 || got[0].ID != justNow.ID || got[1].ID != longAgo.ID {
		t.Fatalf("unpaid = %+v", got)
	}

	paid := func(id string, isPaid bool) (b booking.Booking) {
		a.do(c, "PUT", "/bookings/"+id+"/paid", obj{"paid": isPaid}, http.StatusOK, &b)
		return b
	}
	paid(longAgo.ID, true)
	if b := paid(longAgo.ID, true); !b.Paid {
		t.Error("session isn't paid after noting it twice")
	}
	paid(ahead.ID, true) // in advance
	if got, want := earnings(), (booking.Earnings{UnpaidSessions: 1, UnpaidAmount: 800, MonthSessions: 1, MonthAmount: 800}); got != want {
		t.Errorf("earnings = %+v, want %+v", got, want)
	}
	var seen booking.Booking
	if a.do(learner, "GET", "/bookings/"+longAgo.ID, nil, http.StatusOK, &seen); !seen.Paid {
		t.Error("the learner doesn't see that it is paid")
	}
	if b := paid(longAgo.ID, false); b.Paid || earnings().UnpaidSessions != 2 {
		t.Error("the note can't be taken back")
	}

	// Paid in advance, then cancelled and paid back.
	a.do(learner, "POST", "/bookings/"+ahead.ID+"/cancel", nil, http.StatusOK, nil)
	if b := paid(ahead.ID, false); b.Paid {
		t.Error("the note stays after the money was returned")
	}

	a.wantCode(c, "PUT", "/bookings/"+off.ID+"/paid", obj{"paid": true}, http.StatusConflict, "SESSION_CANCELLED")
	a.do(c, "PUT", "/bookings/"+ahead.ID+"/paid", obj{}, http.StatusUnprocessableEntity, nil)
	a.do(learner, "PUT", "/bookings/"+ahead.ID+"/paid", obj{"paid": true}, http.StatusForbidden, nil)
	a.do(learner, "GET", "/me/earnings", nil, http.StatusForbidden, nil)
	a.do(learner, "GET", "/me/bookings?as=coachee&when=unpaid", nil, http.StatusUnprocessableEntity, nil)
}

func TestLearnerBooksTheSameTimeForSeveralWeeks(t *testing.T) {
	a := newAPI(t)
	c, learner, other := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Meera")
	// Tomorrow at the latest there are two in a row.
	free := a.slots(c)
	i := slices.IndexFunc(free[1:], func(ms int64) bool { return slices.Contains(free, ms-3_600_000) })
	start := free[1:][i] - 3_600_000
	later := func() []int64 {
		var s booking.Slots
		a.do(nil, "GET", fmt.Sprintf("/coaches/%s/later-slots?startsAtEpochMs=%d", c.id, start), nil, http.StatusOK, &s)
		return s.StartsAtEpochMs
	}
	const week = 7 * 24 * 3_600_000
	weeks := later()
	if !slices.Equal(weeks, []int64{start + week, start + 2*week, start + 3*week, start + 4*week}) {
		t.Fatalf("later weeks = %v after %d", weeks, start)
	}

	// Someone has the next week already.
	a.book(other, c, weeks[0])
	if got := later(); !slices.Equal(got, weeks[1:]) {
		t.Fatalf("later weeks with one taken = %v", got)
	}
	body := bookingBody(c, start)
	body["requestId"] = uuid.New()
	body["laterStartsAtEpochMs"] = weeks
	a.wantCode(learner, "POST", "/bookings", body, http.StatusConflict, "LATER_SLOT_TAKEN")
	body["laterStartsAtEpochMs"] = []int64{start + week/2}
	a.wantCode(learner, "POST", "/bookings", body, http.StatusConflict, "LATER_SLOT_TAKEN")
	if got := a.bookings(learner, "coachee", "upcoming"); len(got) != 0 {
		t.Fatalf("a refused request booked %+v", got)
	}

	// Only the later weeks can be that far ahead, not the first session.
	farAhead := bookingBody(c, weeks[2])
	farAhead["laterStartsAtEpochMs"] = []int64{weeks[3]}
	a.wantCode(learner, "POST", "/bookings", farAhead, http.StatusConflict, "SLOT_TAKEN")

	body["laterStartsAtEpochMs"] = []int64{weeks[3], weeks[1], weeks[1]}
	var first booking.Booking
	a.do(learner, "POST", "/bookings", body, http.StatusCreated, &first)
	a.do(learner, "POST", "/bookings", body, http.StatusOK, nil) // a retry
	got := a.bookings(learner, "coachee", "upcoming")
	if len(got) != 3 || first.StartsAtEpochMs != start || got[1].StartsAtEpochMs != weeks[1] || got[2].StartsAtEpochMs != weeks[3] || got[2].Price != 800 {
		t.Fatalf("booked = %+v", got)
	}
	if texts := a.messages(c, first.ThreadID); len(texts) != 2 || strings.Count(texts[0], "\nand ") != 2 || strings.Count(texts[1], "\nand ") != 2 {
		t.Errorf("messages = %q", texts)
	}

	// Two more would fit, three don't.
	more := bookingBody(c, start+3_600_000)
	more["laterStartsAtEpochMs"] = []int64{start + 3_600_000 + week, start + 3_600_000 + 2*week}
	a.wantCode(learner, "POST", "/bookings", more, http.StatusConflict, "TOO_MANY_SESSIONS")

	a.do(learner, "POST", "/bookings/"+first.ID+"/cancel", nil, http.StatusOK, nil)
	if got := a.bookings(learner, "coachee", "upcoming"); len(got) != 2 {
		t.Errorf("cancelling one week left %d sessions, want 2", len(got))
	}

	// One that is weeks ahead can move to a day near it.
	far := got[2]
	dayBefore := far.StartsAtEpochMs - 24*3_600_000
	var times booking.Slots
	if a.do(learner, "GET", "/bookings/"+far.ID+"/slots", nil, http.StatusOK, &times); !slices.Contains(times.StartsAtEpochMs, dayBefore) {
		t.Errorf("times for the session at %d = %v, want one a day before", far.StartsAtEpochMs, times.StartsAtEpochMs)
	}
	a.do(learner, "POST", "/bookings/"+far.ID+"/move", obj{"startsAtEpochMs": dayBefore}, http.StatusOK, nil)

	// One within the usual two weeks can't be walked out of them.
	free = a.slots(c)
	ravi := a.newLearner("Ravi")
	last := a.book(ravi, c, free[len(free)-1])
	a.do(ravi, "GET", "/bookings/"+last.ID+"/slots", nil, http.StatusOK, &times)
	if latest := slices.Max(times.StartsAtEpochMs); latest > last.StartsAtEpochMs {
		t.Errorf("a session at %d can move to %d, beyond the usual days", last.StartsAtEpochMs, latest)
	}

	// And the coach can close a time in those weeks.
	a.do(c, "PUT", fmt.Sprintf("/me/session-times/%d", weeks[2]), obj{"closed": true}, http.StatusOK, nil)
	if got := later(); slices.Contains(got, weeks[2]) {
		t.Error("a closed time is still offered as a later week")
	}
}

func TestEarlierSummariesOfAPair(t *testing.T) {
	a := newAPI(t)
	c, learner, other := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Zoya")
	free := a.slots(c)
	write := func(u *user, slot int, ago, summary string) string {
		id := a.book(u, c, free[slot]).ID
		if _, err := a.pool.Exec(t.Context(),
			`UPDATE bookings SET starts_at = now() - $2::interval, ends_at = now() - $2::interval + interval '1 hour' WHERE id = $1`, id, ago); err != nil {
			t.Fatal(err)
		}
		a.do(c, "PUT", "/bookings/"+id+"/summary", obj{"summary": summary}, http.StatusOK, nil)
		return id
	}
	first := write(learner, 0, "21 days", "Serve")
	second := write(learner, 1, "14 days", "Backhand")
	write(learner, 2, "7 days", "") // nothing written
	write(other, 3, "10 days", "Someone else's")
	next := a.book(learner, c, free[4]).ID

	earlier := func(u *user, id, query string) (ids []string, total int) {
		var page struct {
			Items []booking.Summary `json:"items"`
			Total int               `json:"total"`
		}
		a.do(u, "GET", "/bookings/"+id+"/earlier-summaries"+query, nil, http.StatusOK, &page)
		for _, s := range page.Items {
			ids = append(ids, s.BookingID)
		}
		return ids, page.Total
	}
	for _, u := range []*user{c, learner} {
		if ids, total := earlier(u, next, ""); !slices.Equal(ids, []string{second, first}) || total != 2 {
			t.Errorf("before the next session: %v of %d", ids, total)
		}
	}
	if ids, total := earlier(learner, next, "?limit=1"); !slices.Equal(ids, []string{second}) || total != 2 {
		t.Errorf("first page: %v of %d", ids, total)
	}
	if ids, total := earlier(learner, next, "?offset=20"); len(ids) != 0 || total != 2 {
		t.Errorf("beyond the last page: %v of %d", ids, total)
	}
	if ids, _ := earlier(learner, second, ""); !slices.Equal(ids, []string{first}) {
		t.Errorf("before the second session: %v", ids)
	}
	a.do(other, "GET", "/bookings/"+next+"/earlier-summaries", nil, http.StatusForbidden, nil)
}
