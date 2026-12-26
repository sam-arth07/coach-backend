package apitest

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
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
			ends_at = now() + $2::interval + interval '10 minutes', created_at = now() - $3::interval WHERE id = $1`,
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
