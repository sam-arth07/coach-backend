package apitest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"coach-backend/internal/booking"
)

func (a *api) registerDevice(u *user, deviceID string) {
	a.t.Helper()
	a.do(u, "PUT", "/me/push-device", obj{"deviceId": deviceID}, http.StatusNoContent, nil)
}

func TestMessagesNotifyTheOtherSide(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")
	a.registerDevice(c, "coach-phone")
	a.registerDevice(learner, "learner-phone")

	a.do(learner, "POST", "/interests", interestBody(c, "Can we start on Monday?"), http.StatusCreated, nil)
	threadID := a.threads(c, "coach")[0].ID
	expectPush := func(device, title, body, role string) {
		t.Helper()
		sent := a.sentPushes()
		if len(sent) != 1 {
			t.Fatalf("%d notifications, want 1: %+v", len(sent), sent)
		}
		p := sent[0]
		if p.device != device || p.Title != title || p.Body != body || p.Data["role"] != role || p.Data["threadId"] != threadID {
			t.Fatalf("got %+v, want %q from %q on %s as %s", p, body, title, device, role)
		}
	}
	expectPush("coach-phone", "Ravi", "Can we start on Monday?", "COACH")

	reply := obj{"text": "Yes, at 5", "requestId": "0b9e2c1e-6f2f-4d8e-9d3c-3f1f0f0a7b11"}
	path := "/threads/" + threadID + "/messages"
	a.do(c, "POST", path, reply, http.StatusCreated, nil)
	expectPush("learner-phone", "Asha", "Yes, at 5", "COACHEE")

	a.do(c, "POST", path, reply, http.StatusOK, nil)
	if sent := a.sentPushes(); len(sent) != 0 {
		t.Fatalf("a retried request notified again: %+v", sent)
	}
}

func TestRegisterDeviceNeedsASessionAndAnID(t *testing.T) {
	a := newAPI(t)
	a.do(nil, "PUT", "/me/push-device", obj{"deviceId": "phone"}, http.StatusUnauthorized, nil)
	a.do(a.newUser(), "PUT", "/me/push-device", obj{}, http.StatusUnprocessableEntity, nil)
}

func TestDeletingAnAccountNotifiesTheOtherSideOnly(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	a.registerDevice(c, "coach-phone")
	a.registerDevice(learner, "learner-phone")
	a.book(learner, c, a.slots(c)[0])
	a.sentPushes()

	a.do(learner, "DELETE", "/me", nil, http.StatusNoContent, nil)

	if sent := a.sentPushes(); len(sent) != 1 || sent[0].device != "coach-phone" {
		t.Errorf("sent = %+v, want the cancellation on the coach's phone", sent)
	}
	if n := a.count("push_devices"); n != 1 {
		t.Errorf("%d devices, want only the coach's", n)
	}
}

func TestBothSidesAreRemindedOfASessionOnce(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	a.registerDevice(c, "coach-phone")
	a.registerDevice(learner, "learner-phone")
	slots := a.slots(c)
	// The last ones, so that moving some to today can't make them overlap.
	soon, cancelled, tomorrow, justBooked := a.book(learner, c, slots[len(slots)-1]), a.book(learner, c, slots[len(slots)-2]),
		a.book(learner, c, slots[len(slots)-3]), a.book(learner, c, slots[len(slots)-4])
	a.do(learner, "POST", "/bookings/"+cancelled.ID+"/cancel", nil, http.StatusOK, nil)
	move := func(id string, startsIn, bookedAgo time.Duration) {
		t.Helper()
		if _, err := a.pool.Exec(t.Context(), `UPDATE bookings SET starts_at = now() + $2::interval,
			ends_at = now() + $2::interval + interval '10 minutes', updated_at = now() - $3::interval WHERE id = $1`,
			id, startsIn, bookedAgo); err != nil {
			t.Fatal(err)
		}
	}
	move(soon.ID, 40*time.Minute, 24*time.Hour)
	move(cancelled.ID, 40*time.Minute, 24*time.Hour)
	move(tomorrow.ID, 24*time.Hour, 24*time.Hour)
	move(justBooked.ID, 55*time.Minute, 10*time.Minute)
	a.sentPushes()

	if err := a.reminders.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	sent := a.sentPushes()
	slices.SortFunc(sent, func(x, y sentPush) int { return strings.Compare(x.device, y.device) })
	if len(sent) != 2 {
		t.Fatalf("%d notifications, want one for each side of one session: %+v", len(sent), sent)
	}
	for i, want := range []struct{ device, title, role string }{
		{"coach-phone", "Session with Ravi", "COACH"},
		{"learner-phone", "Session with Asha", "COACHEE"},
	} {
		p := sent[i]
		if p.device != want.device || p.Title != want.title || p.Body != "Starts in 40 minutes" ||
			p.Data["type"] != "session" || p.Data["role"] != want.role || p.Data["bookingId"] != soon.ID {
			t.Errorf("got %+v, want %+v", p, want)
		}
	}

	if err := a.reminders.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if sent := a.sentPushes(); len(sent) != 0 {
		t.Errorf("reminded again: %+v", sent)
	}
}

func TestCancelledOrMovedSessionTakesBackThePhonesReminder(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	a.registerDevice(c, "coach-phone")
	a.registerDevice(learner, "learner-phone")
	slots := a.slots(c)
	session := a.book(learner, c, slots[len(slots)-1])
	a.allPushes()

	expectTakenBack := func(startsAt int64) {
		t.Helper()
		var devices []string
		for _, p := range a.allPushes() {
			if p.Title != "" {
				continue // the chat message about it
			}
			if want := fmt.Sprintf("session-%s-%d", session.ID, startsAt); p.Unschedule != want {
				t.Errorf("takes back %q, want %q", p.Unschedule, want)
			}
			devices = append(devices, p.device)
		}
		slices.Sort(devices)
		if !slices.Equal(devices, []string{"coach-phone", "learner-phone"}) {
			t.Errorf("taken back on %v", devices)
		}
	}
	a.do(learner, "POST", "/bookings/"+session.ID+"/move", obj{"startsAtEpochMs": slots[len(slots)-2]}, http.StatusOK, nil)
	expectTakenBack(slots[len(slots)-1])
	a.do(c, "POST", "/bookings/"+session.ID+"/cancel", nil, http.StatusOK, nil)
	expectTakenBack(slots[len(slots)-2])
}

func TestLearnerIsAskedToRateACoachOnce(t *testing.T) {
	a := newAPI(t)
	c, learner, rated := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Meera")
	a.registerDevice(c, "coach-phone")
	a.registerDevice(learner, "learner-phone")
	a.registerDevice(rated, "rated-phone")
	slots := a.slots(c)
	first, second, other, old := a.book(learner, c, slots[0]), a.book(learner, c, slots[1]), a.book(rated, c, slots[2]), a.book(learner, c, slots[3])
	a.do(rated, "POST", "/coaches/"+c.id.String()+"/reviews", obj{"rating": 5}, http.StatusCreated, nil)
	end := func(id string, ago time.Duration) {
		t.Helper()
		if _, err := a.pool.Exec(t.Context(), `UPDATE bookings SET starts_at = now() - $2::interval - interval '10 minutes',
			ends_at = now() - $2::interval WHERE id = $1`, id, ago); err != nil {
			t.Fatal(err)
		}
	}
	sweep := func() []sentPush {
		t.Helper()
		if err := a.reminders.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		return a.sentPushes()
	}
	end(old.ID, 5*time.Hour)
	end(other.ID, 40*time.Minute)
	a.sentPushes()
	if sent := sweep(); len(sent) != 0 {
		t.Fatalf("asked about a session long ago or a coach who is rated: %+v", sent)
	}

	end(first.ID, 20*time.Minute)
	sent := sweep()
	if len(sent) != 1 || sent[0].device != "learner-phone" || sent[0].Title != "How was your session with Asha?" ||
		sent[0].Data["bookingId"] != first.ID || sent[0].Data["role"] != "COACHEE" {
		t.Fatalf("sent = %+v, want one question for the learner", sent)
	}

	end(second.ID, time.Minute)
	if sent := sweep(); len(sent) != 0 {
		t.Errorf("asked again after the next session: %+v", sent)
	}
}

func TestReviewsAndAnswersNotifyTheOtherSide(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")
	a.do(learner, "POST", "/interests", interestBody(c, "hi"), http.StatusCreated, nil)
	a.sentPushes()
	a.registerDevice(c, "coach-phone")
	a.registerDevice(learner, "learner-phone")
	reviews := "/coaches/" + c.id.String() + "/reviews"
	expect := func(want ...string) {
		t.Helper()
		var got []string
		for _, p := range a.sentPushes() {
			got = append(got, strings.Join([]string{p.device, p.Data["type"], p.Data["role"], p.Title, p.Body}, "|"))
		}
		if !slices.Equal(got, want) {
			t.Errorf("sent %q, want %q", got, want)
		}
	}

	a.do(learner, "POST", reviews, obj{"rating": 5}, http.StatusCreated, nil)
	expect("coach-phone|review|COACH|Ravi rated you 5 out of 5|Read and answer it")
	a.do(learner, "POST", reviews, obj{"rating": 5}, http.StatusOK, nil)
	expect()
	a.do(learner, "POST", reviews, obj{"rating": 4, "comment": "Patient"}, http.StatusOK, nil)
	expect("coach-phone|review|COACH|Ravi rated you 4 out of 5|Patient")

	// More than Firebase takes, so it is cut short.
	a.do(learner, "POST", reviews, obj{"rating": 4, "comment": strings.Repeat("é", 5000)}, http.StatusOK, nil)
	expect("coach-phone|review|COACH|Ravi rated you 4 out of 5|" + strings.Repeat("é", 499) + "…")
	a.do(learner, "POST", reviews, obj{"rating": 4, "comment": "Patient"}, http.StatusOK, nil)
	a.sentPushes()

	path := "/me/reviews/" + a.reviews(c)[0].ID + "/reply"
	answer := obj{"rating": 4, "comment": "Patient", "reply": "Thanks"}
	a.do(c, "PUT", path, answer, http.StatusNoContent, nil)
	expect("learner-phone|reviewAnswer|COACHEE|Asha answered your review|Thanks")
	answer["reply"] = "Thanks!"
	a.do(c, "PUT", path, answer, http.StatusNoContent, nil)
	answer["reply"] = ""
	a.do(c, "PUT", path, answer, http.StatusNoContent, nil)
	expect()
}

func TestLearnerChangesTheirNoteBeforeTheSession(t *testing.T) {
	a := newAPI(t)
	c, learner, stranger := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Zoya")
	free := a.slots(c)
	b, off := a.book(learner, c, free[0]), a.book(learner, c, free[1])
	path := "/bookings/" + b.ID + "/note"
	a.registerDevice(c, "coach-phone")
	a.sentPushes()

	note := func() string {
		var seen booking.Booking
		a.do(c, "GET", "/bookings/"+b.ID, nil, http.StatusOK, &seen)
		return seen.Note
	}
	a.do(learner, "PUT", path, obj{"note": " My knee hurts \n"}, http.StatusOK, nil)
	if got := a.sentPushes(); note() != "My knee hurts" || len(got) != 1 || got[0].Data["bookingId"] != b.ID || got[0].Body != "My knee hurts" {
		t.Errorf("note = %q, notifications = %+v", note(), got)
	}
	// Saying the same again or removing it is no news.
	a.do(learner, "PUT", path, obj{"note": "My knee hurts"}, http.StatusOK, nil)
	a.do(learner, "PUT", path, obj{"note": ""}, http.StatusOK, nil)
	if got := a.sentPushes(); note() != "" || len(got) != 0 {
		t.Errorf("note = %q, notifications = %+v", note(), got)
	}

	a.do(learner, "PUT", path, obj{}, http.StatusUnprocessableEntity, nil)
	a.do(learner, "PUT", path, obj{"note": strings.Repeat("é", 1001)}, http.StatusUnprocessableEntity, nil)
	a.do(c, "PUT", path, obj{"note": "Hi"}, http.StatusForbidden, nil)
	a.do(stranger, "PUT", path, obj{"note": "Hi"}, http.StatusForbidden, nil)

	a.do(learner, "POST", "/bookings/"+off.ID+"/cancel", nil, http.StatusOK, nil)
	a.wantCode(learner, "PUT", "/bookings/"+off.ID+"/note", obj{"note": "Hi"}, http.StatusConflict, "SESSION_STARTED")
	if _, err := a.pool.Exec(t.Context(),
		`UPDATE bookings SET starts_at = now() - interval '1 minute' WHERE id = $1`, b.ID); err != nil {
		t.Fatal(err)
	}
	a.wantCode(learner, "PUT", path, obj{"note": "Hi"}, http.StatusConflict, "SESSION_STARTED")
}

func TestCoachSummarizesASession(t *testing.T) {
	a := newAPI(t)
	c, learner, stranger := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Zoya")
	free := a.slots(c)
	done, ahead := a.book(learner, c, free[0]), a.book(learner, c, free[1])
	path := "/bookings/" + done.ID + "/summary"
	a.wantCode(c, "PUT", path, obj{"summary": "Too early"}, http.StatusConflict, "SESSION_NOT_STARTED")
	if _, err := a.pool.Exec(t.Context(),
		`UPDATE bookings SET starts_at = now() - interval '1 minute' WHERE id = $1`, done.ID); err != nil {
		t.Fatal(err)
	}
	a.registerDevice(learner, "learner-phone")
	a.sentPushes()

	summary := func() string {
		var b booking.Booking
		a.do(learner, "GET", "/bookings/"+done.ID, nil, http.StatusOK, &b)
		return b.Summary
	}
	a.do(c, "PUT", path, obj{"summary": " Practise scales \n"}, http.StatusOK, nil)
	if got := a.sentPushes(); summary() != "Practise scales" || len(got) != 1 || got[0].Data["bookingId"] != done.ID || got[0].Body != "Practise scales" {
		t.Errorf("summary = %q, notifications = %+v", summary(), got)
	}
	// Correcting or removing it is no news.
	a.do(c, "PUT", path, obj{"summary": "Practise scales daily"}, http.StatusOK, nil)
	if got := summary(); got != "Practise scales daily" {
		t.Errorf("summary = %q after correcting it", got)
	}
	a.do(c, "PUT", path, obj{"summary": ""}, http.StatusOK, nil)
	if got := a.sentPushes(); summary() != "" || len(got) != 0 {
		t.Errorf("summary = %q, notifications = %+v", summary(), got)
	}

	a.do(c, "PUT", path, obj{}, http.StatusUnprocessableEntity, nil)
	a.do(c, "PUT", path, obj{"summary": strings.Repeat("é", 2001)}, http.StatusUnprocessableEntity, nil)
	a.do(learner, "PUT", path, obj{"summary": "Hi"}, http.StatusForbidden, nil)
	a.do(stranger, "PUT", path, obj{"summary": "Hi"}, http.StatusForbidden, nil)

	a.do(learner, "POST", "/bookings/"+ahead.ID+"/cancel", nil, http.StatusOK, nil)
	a.wantCode(c, "PUT", "/bookings/"+ahead.ID+"/summary", obj{"summary": "Hi"}, http.StatusConflict, "SESSION_NOT_STARTED")
	a.do(c, "PUT", path, obj{"summary": "Good start"}, http.StatusOK, nil)
	a.do(learner, "DELETE", "/me", nil, http.StatusNoContent, nil)
	a.wantCode(c, "PUT", path, obj{"summary": "Hi"}, http.StatusConflict, "ACCOUNT_DELETED")
}

func TestLearnersHearAboutAFreeTime(t *testing.T) {
	a := newAPI(t)
	c, other := a.newBookableCoach(), a.newBookableCoach()
	learner, gone, changedMind := a.newLearner("Ravi"), a.newLearner("Meera"), a.newLearner("Zoya")
	everyDay := []string{}
	for d := range 16 {
		everyDay = append(everyDay, time.Now().AddDate(0, 0, d-1).Format(time.DateOnly))
	}
	setHours := func(u *user, daysOff []string) {
		hours := hoursBody("MONDAY", "TUESDAY", "WEDNESDAY", "THURSDAY", "FRIDAY", "SATURDAY", "SUNDAY")
		hours["daysOff"] = daysOff
		a.do(u, "PUT", "/me/booking-hours", hours, http.StatusOK, nil)
	}
	setHours(c, everyDay)
	setHours(other, everyDay)
	path := func(c *user) string { return "/coaches/" + c.id.String() + "/free-time-alert" }
	isOn := func() bool {
		var got struct{ On bool }
		a.do(learner, "GET", path(c), nil, http.StatusOK, &got)
		return got.On
	}
	sweep := func() []sentPush {
		t.Helper()
		if err := a.alerts.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		return a.sentPushes()
	}

	if isOn() {
		t.Error("on before asking for it")
	}
	for _, u := range []*user{learner, gone, changedMind} {
		a.registerDevice(u, u.id.String())
		a.do(u, "PUT", path(c), obj{"on": true}, http.StatusOK, nil)
		a.do(u, "PUT", path(c), obj{"on": true}, http.StatusOK, nil)
	}
	a.do(learner, "PUT", path(other), obj{"on": true}, http.StatusOK, nil)
	a.do(changedMind, "PUT", path(c), obj{"on": false}, http.StatusOK, nil)
	a.do(gone, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if got := sweep(); len(got) != 0 || !isOn() {
		t.Fatalf("told while nothing is free: %+v", got)
	}

	setHours(c, []string{})
	got := sweep()
	if len(got) != 1 || got[0].device != learner.id.String() || got[0].Data["type"] != "freeTime" || got[0].Data["coachId"] != c.id.String() {
		t.Fatalf("notifications = %+v, want one for the learner who still waits", got)
	}
	if again := sweep(); len(again) != 0 || isOn() {
		t.Errorf("told again: %+v", again)
	}
	if n := a.count("free_time_alerts"); n != 1 {
		t.Errorf("%d alerts left, want the one about the other coach", n)
	}
	a.do(other, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if n := a.count("free_time_alerts"); n != 0 {
		t.Errorf("%d alerts about a deleted coach", n)
	}
	a.do(learner, "PUT", path(other), obj{"on": true}, http.StatusNotFound, nil)

	a.do(learner, "PUT", path(c), obj{}, http.StatusUnprocessableEntity, nil)
	a.do(learner, "PUT", path(learner), obj{"on": true}, http.StatusNotFound, nil)
	a.do(c, "PUT", path(c), obj{"on": true}, http.StatusForbidden, nil)
}
