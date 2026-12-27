package apitest

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"coach-backend/internal/booking"
)

func (a *api) prepaid(u *user) []booking.PrepaidWith {
	a.t.Helper()
	var list []booking.PrepaidWith
	a.do(u, "GET", "/me/prepaid-sessions", nil, http.StatusOK, &list)
	return list
}

func TestBookingsUseUpPrepaidSessions(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	threadID := a.newThread(learner, c).ID
	path := "/me/learners/" + threadID + "/prepaid-sessions"
	left := func(want int32) {
		t.Helper()
		if got := a.learnerOf(c, threadID).PrepaidSessions; got != want {
			t.Errorf("the coach sees %d left, want %d", got, want)
		}
		var sum int32
		for _, p := range a.prepaid(learner) {
			sum += p.Sessions
		}
		if sum != want {
			t.Errorf("the learner sees %d left, want %d", sum, want)
		}
	}
	lastMessage := func() string {
		msgs := a.messagesAfter(learner, threadID, "")
		return msgs[len(msgs)-1].Text
	}

	left(0)
	for _, bad := range []obj{{}, {"sessions": -1}, {"sessions": 101}} {
		a.do(c, "PUT", path, bad, http.StatusUnprocessableEntity, nil)
	}
	a.do(learner, "PUT", path, obj{"sessions": 3}, http.StatusForbidden, nil)
	a.do(a.newBookableCoach(), "PUT", path, obj{"sessions": 3}, http.StatusNotFound, nil)

	before := len(a.messagesAfter(learner, threadID, ""))
	a.do(c, "PUT", path, obj{"sessions": 3, "was": 0}, http.StatusOK, nil)
	a.do(c, "PUT", path, obj{"sessions": 3, "was": 0}, http.StatusOK, nil)
	if got := lastMessage(); got != "You have 3 prepaid sessions with me now." || len(a.messagesAfter(learner, threadID, "")) != before+1 {
		t.Errorf("the learner was told %q", got)
	}
	left(3)
	if got := a.prepaid(learner)[0]; got.CoachID != c.id.String() || got.CoachName == "" {
		t.Errorf("prepaid with %+v", got)
	}

	free := a.slots(c)
	first := a.book(learner, c, free[0])
	if !first.Paid || !first.Prepaid {
		t.Errorf("booked = %+v", first)
	}
	if got := lastMessage(); !strings.HasSuffix(got, "\nPrepaid, 2 left") {
		t.Errorf("confirmed with %q", got)
	}
	left(2)
	a.wantCode(c, "PUT", path, obj{"sessions": 13, "was": 3}, http.StatusConflict, "PREPAID_CHANGED")
	// Nobody else uses them up.
	if other := a.book(a.newLearner("Meera"), c, free[1]); other.Paid || other.Prepaid {
		t.Errorf("someone else's = %+v", other)
	}
	left(2)

	// A cancellation by either side gives it back.
	for _, by := range []*user{learner, c} {
		b := a.book(learner, c, free[2])
		left(1)
		var off booking.Booking
		a.do(by, "POST", "/bookings/"+b.ID+"/cancel", nil, http.StatusOK, &off)
		if off.Paid || off.Prepaid {
			t.Errorf("cancelled = %+v", off)
		}
		a.do(by, "POST", "/bookings/"+b.ID+"/cancel", nil, http.StatusOK, nil)
		left(2)
	}

	// One that the coach says isn't paid after all doesn't count as prepaid any more.
	refunded := a.book(learner, c, free[2])
	var unpaid booking.Booking
	a.do(c, "PUT", "/bookings/"+refunded.ID+"/paid", obj{"paid": false}, http.StatusOK, &unpaid)
	if unpaid.Paid || unpaid.Prepaid {
		t.Errorf("not paid after all = %+v", unpaid)
	}
	a.do(c, "POST", "/bookings/"+refunded.ID+"/cancel", nil, http.StatusOK, nil)
	left(1)

	a.book(learner, c, free[2])
	left(0)
	if last := a.book(learner, c, free[3]); last.Paid || last.Prepaid {
		t.Errorf("booked with none left = %+v", last)
	}
}

func TestSomeOfTheLaterWeeksCanBePrepaid(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	threadID := a.newThread(learner, c).ID
	a.do(c, "PUT", "/me/learners/"+threadID+"/prepaid-sessions", obj{"sessions": 2}, http.StatusOK, nil)
	start := time.UnixMilli(a.slots(c)[0])
	body := bookingBody(c, start.UnixMilli())
	body["laterStartsAtEpochMs"] = []int64{start.AddDate(0, 0, 7).UnixMilli(), start.AddDate(0, 0, 14).UnixMilli()}
	a.do(learner, "POST", "/bookings", body, http.StatusCreated, nil)
	var prepaid []bool
	for _, b := range a.bookings(learner, "coachee", "upcoming") {
		prepaid = append(prepaid, b.Prepaid && b.Paid)
	}
	if !slices.Equal(prepaid, []bool{true, true, false}) {
		t.Errorf("prepaid = %v", prepaid)
	}
	msgs := a.messagesAfter(learner, threadID, "")
	if got := msgs[len(msgs)-1].Text; !strings.HasSuffix(got, "\n2 of them prepaid, none left") {
		t.Errorf("confirmed with %q", got)
	}
}

func TestPrepaidSessionsAreCountedRightWhenEverythingHappensAtOnce(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	threadID := a.newThread(learner, c).ID
	path := "/me/learners/" + threadID + "/prepaid-sessions"
	a.do(c, "PUT", path, obj{"sessions": 3}, http.StatusOK, nil)
	free := a.slots(c)
	old := a.book(learner, c, free[0])

	var wg sync.WaitGroup
	wg.Go(func() { a.request(c, "POST", "/bookings/"+old.ID+"/cancel", nil) })
	for i := range 4 {
		body := bookingBody(c, free[1+i])
		body["requestId"] = uuid.NewString()
		for range 2 {
			wg.Go(func() { a.request(learner, "POST", "/bookings", body) })
		}
	}
	added := false
	wg.Go(func() { added = a.request(c, "PUT", path, obj{"sessions": 12, "was": 2}).Code == http.StatusOK })
	wg.Wait()

	total := int(a.learnerOf(c, threadID).PrepaidSessions)
	for _, b := range a.bookings(learner, "coachee", "upcoming") {
		if b.Prepaid {
			total++
		}
	}
	want := 3
	if added {
		want = 13
	}
	if total != want {
		t.Errorf("%d prepaid in all, want %d (added: %v)", total, want, added)
	}
}

func TestPrepaidSessionsGoWithEitherAccount(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	threadID := a.newThread(learner, c).ID
	path := "/me/learners/" + threadID + "/prepaid-sessions"
	a.do(c, "PUT", path, obj{"sessions": 2}, http.StatusOK, nil)
	a.book(learner, c, a.slots(c)[0])

	other := a.newBookableCoach()
	a.do(other, "PUT", "/me/learners/"+a.newThread(learner, other).ID+"/prepaid-sessions", obj{"sessions": 5}, http.StatusOK, nil)
	a.do(other, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if got := a.prepaid(learner); len(got) != 1 || got[0].CoachID != c.id.String() {
		t.Errorf("left with %+v", got)
	}
	a.do(learner, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if got := a.learnerOf(c, threadID).PrepaidSessions; got != 0 {
		t.Errorf("%d left with a deleted account", got)
	}
	a.wantCode(c, "PUT", path, obj{"sessions": 2}, http.StatusConflict, "ACCOUNT_DELETED")
}

func TestPrepaidSessionsOfAnAccountThatIsDeletedAtTheSameMoment(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	free := a.slots(c)
	for i := range 8 {
		learner := a.newLearner("Ravi")
		b := a.book(learner, c, free[i])
		path := "/me/learners/" + b.ThreadID + "/prepaid-sessions"
		var set, deleted int
		var wg sync.WaitGroup
		wg.Go(func() { set = a.request(c, "PUT", path, obj{"sessions": 5}).Code })
		wg.Go(func() { deleted = a.request(learner, "DELETE", "/me", nil).Code })
		wg.Wait()
		if deleted != http.StatusNoContent || (set != http.StatusOK && set != http.StatusConflict) {
			t.Fatalf("round %d: deleting answered %d, setting %d", i, deleted, set)
		}
		if got := a.learnerOf(c, b.ThreadID).PrepaidSessions; got != 0 {
			t.Errorf("round %d: %d left with a deleted account", i, got)
		}
	}
}
