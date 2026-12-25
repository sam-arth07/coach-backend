package apitest

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"coach-backend/internal/booking"
	"coach-backend/internal/coach"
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

	a.do(c, "PUT", "/me/booking-hours", hoursBody(), http.StatusOK, nil)
	if got := a.slots(c); len(got) != 0 {
		t.Errorf("free times after clearing the hours: %v", got)
	}
	a.do(a.newLearner("Ravi"), "PUT", "/me/booking-hours", hoursBody("MONDAY"), http.StatusForbidden, nil)
	a.do(nil, "GET", "/coaches/"+uuid.NewString()+"/slots", nil, http.StatusNotFound, nil)
}

func TestBookingFromRequestToAccepted(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	b := a.book(learner, c, free[0])
	if b.Status != "PENDING" || !b.Upcoming || b.Price != 800 || b.CoachName != "Asha" || b.CoacheeName != "Ravi" || b.EndsAtEpochMs-b.StartsAtEpochMs != 3_600_000 {
		t.Fatalf("booking = %+v", b)
	}
	if got := a.slots(c); slices.Contains(got, free[0]) || len(got) != len(free)-1 {
		t.Error("a requested time is still free")
	}
	texts := a.messages(c, b.ThreadID)
	if len(texts) != 1 || !strings.HasPrefix(texts[0], "Session request: ") || !strings.Contains(texts[0], "IST, online\nComplete beginner") {
		t.Fatalf("messages = %q", texts)
	}

	a.do(learner, "POST", "/bookings/"+b.ID+"/accept", nil, http.StatusForbidden, nil)
	a.do(a.newLearner("Meera"), "GET", "/bookings/"+b.ID, nil, http.StatusForbidden, nil)
	for range 2 { // the second is a retry, which must not send a second message
		a.do(c, "POST", "/bookings/"+b.ID+"/accept", nil, http.StatusOK, &b)
		if b.Status != "CONFIRMED" {
			t.Fatalf("status = %s", b.Status)
		}
	}
	if texts := a.messages(learner, b.ThreadID); len(texts) != 2 || !strings.HasPrefix(texts[1], "Session accepted: ") {
		t.Errorf("messages = %q", texts)
	}
	a.wantCode(c, "POST", "/bookings/"+b.ID+"/decline", nil, http.StatusConflict, "BOOKING_CHANGED")
	if n := len(a.messages(learner, b.ThreadID)); n != 2 {
		t.Errorf("a refused change left a message: %d messages", n)
	}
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
	a.do(c, "POST", "/bookings/"+b.ID+"/accept", nil, http.StatusOK, nil)
	a.do(c, "POST", "/bookings/"+b.ID+"/cancel", obj{"reason": "I'm unwell"}, http.StatusOK, &b)
	if b.Status != "CANCELLED" || b.Upcoming || b.CancelledByCoach == nil || !*b.CancelledByCoach {
		t.Fatalf("booking = %+v", b)
	}
	if texts := a.messages(learner, b.ThreadID); !strings.HasSuffix(texts[len(texts)-1], "\nI'm unwell") {
		t.Errorf("messages = %q", texts)
	}
	if got := a.bookings(learner, "coachee", "past"); len(got) != 1 {
		t.Errorf("past = %+v", got)
	}
	a.book(a.newLearner("Meera"), c, slot)
}

func TestOneTimeGoesToOneLearner(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	slot := a.slots(c)[0]
	const n = 5
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		learner := a.newLearner("Learner")
		wg.Go(func() { codes[i] = a.request(learner, "POST", "/bookings", bookingBody(c, slot)).Code })
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{201, 409, 409, 409, 409}) {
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
	if created != 1 || a.count("bookings") != 1 || a.count("messages") != 1 {
		t.Errorf("codes %v, %d bookings, %d messages; want one of each", codes, a.count("bookings"), a.count("messages"))
	}
}

func TestLearnerCannotHoldTheWholeCalendar(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	free := a.slots(c)
	first := a.book(learner, c, free[0])
	a.book(learner, c, free[1])
	a.book(learner, c, free[2])
	a.wantCode(learner, "POST", "/bookings", bookingBody(c, free[3]), http.StatusConflict, "TOO_MANY_PENDING")
	a.do(c, "POST", "/bookings/"+first.ID+"/accept", nil, http.StatusOK, nil)
	a.book(learner, c, free[3])
}

func TestUnansweredRequestExpires(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	b := a.book(learner, c, a.slots(c)[0])
	a.startInPast(b.ID)
	a.wantCode(c, "POST", "/bookings/"+b.ID+"/accept", nil, http.StatusConflict, "BOOKING_CHANGED")
	if got := a.bookings(c, "coach", "past"); len(got) != 1 || got[0].Status != "EXPIRED" {
		t.Errorf("past = %+v", got)
	}
	if got := a.bookings(c, "coach", "upcoming"); len(got) != 0 {
		t.Errorf("upcoming = %+v", got)
	}
}

func TestSessionInProgressIsStillUpcoming(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	b := a.book(learner, c, a.slots(c)[0])
	a.do(c, "POST", "/bookings/"+b.ID+"/accept", nil, http.StatusOK, nil)
	a.startInPast(b.ID)
	if got := a.bookings(learner, "coachee", "upcoming"); len(got) != 1 {
		t.Errorf("upcoming = %+v", got)
	}
	a.wantCode(learner, "POST", "/bookings/"+b.ID+"/cancel", nil, http.StatusConflict, "BOOKING_CHANGED")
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
