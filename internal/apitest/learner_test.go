package apitest

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"coach-backend/internal/learner"
)

func (a *api) learnerOf(c *user, threadID string) (l learner.Learner) {
	a.t.Helper()
	a.do(c, "GET", "/me/learners/"+threadID, nil, http.StatusOK, &l)
	return l
}

func TestCoachSeesSessionsSoFarAndTheirOwnNote(t *testing.T) {
	a := newAPI(t)
	c, ravi := a.newBookableCoach(), a.newLearner("Ravi")
	slots := a.slots(c)
	done := a.book(ravi, c, slots[0])
	a.book(ravi, c, slots[1])
	off := a.book(ravi, c, slots[2])
	a.do(ravi, "POST", "/bookings/"+off.ID+"/cancel", nil, http.StatusOK, nil)
	path := "/me/learners/" + done.ThreadID

	if l := a.learnerOf(c, done.ThreadID); l != (learner.Learner{}) {
		t.Fatalf("before any session: %+v", l)
	}
	if _, err := a.pool.Exec(context.Background(), `UPDATE bookings
		SET starts_at = now() - interval '2 hours', ends_at = now() - interval '1 hour' WHERE id = $1`, done.ID); err != nil {
		t.Fatal(err)
	}
	a.do(c, "PUT", path+"/note", obj{"text": " Works on the backhand "}, http.StatusOK, nil)
	a.do(c, "PUT", path+"/note", obj{"text": strings.Repeat("a", 2001)}, http.StatusUnprocessableEntity, nil)
	l := a.learnerOf(c, done.ThreadID)
	if l.SessionsDone != 1 || l.LastSessionAtEpochMs == nil || l.Note != "Works on the backhand" {
		t.Errorf("learner = %+v", l)
	}

	// Only this coach can see or change it.
	for _, u := range []*user{ravi, a.newCoach()} {
		a.do(u, "GET", path, nil, http.StatusNotFound, nil)
		a.do(u, "PUT", path+"/note", obj{"text": "x"}, http.StatusNotFound, nil)
	}

	a.do(c, "PUT", path+"/note", obj{"text": " "}, http.StatusOK, nil)
	if n := a.count("learner_notes"); n != 0 {
		t.Errorf("%d notes left, want none", n)
	}
}

func TestNotesGoWithEitherAccount(t *testing.T) {
	a := newAPI(t)
	c, ravi, meera := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Meera")
	slots := a.slots(c)
	withRavi, withMeera := a.book(ravi, c, slots[0]).ThreadID, a.book(meera, c, slots[1]).ThreadID
	for _, thread := range []string{withRavi, withMeera} {
		a.do(c, "PUT", "/me/learners/"+thread+"/note", obj{"text": "Beginner"}, http.StatusOK, nil)
	}

	a.do(ravi, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if got := a.learnerOf(c, withRavi).Note; got != "" {
		t.Errorf("note about a deleted learner = %q", got)
	}
	if got := a.learnerOf(c, withMeera).Note; got != "Beginner" {
		t.Errorf("note about the other learner = %q", got)
	}
	a.wantCode(c, "PUT", "/me/learners/"+withRavi+"/note", obj{"text": "x"}, http.StatusConflict, "ACCOUNT_DELETED")

	a.do(c, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if n := a.count("learner_notes"); n != 0 {
		t.Errorf("%d notes left, want none", n)
	}
}
