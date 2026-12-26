package apitest

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"coach-backend/internal/coachee"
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

func TestCoachListsTheirLearners(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	later, next, done, noted := a.newLearner("Later 100%"), a.newLearner("Next"), a.newLearner("Done"), a.newLearner("Noted")
	list := func(u *user, query string) (names []string, items []learner.Listed) {
		t.Helper()
		var got struct {
			Items []learner.Listed
			Total int
		}
		a.do(u, "GET", "/me/learners"+query, nil, http.StatusOK, &got)
		for _, l := range got.Items {
			names = append(names, l.Name)
		}
		if query == "" && got.Total != len(got.Items) {
			t.Errorf("total = %d, want %d", got.Total, len(got.Items))
		}
		return names, got.Items
	}

	slots := a.slots(c)
	a.book(later, c, slots[2])
	a.book(next, c, slots[1])
	past := a.book(done, c, slots[0])
	off := a.book(noted, c, slots[3])
	a.do(noted, "POST", "/bookings/"+off.ID+"/cancel", nil, http.StatusOK, nil)
	if _, err := a.pool.Exec(context.Background(), `UPDATE bookings
		SET starts_at = now() - interval '2 hours', ends_at = now() - interval '1 hour' WHERE id = $1`, past.ID); err != nil {
		t.Fatal(err)
	}

	// Someone who only cancelled isn't one, until there is a note about them.
	if names, _ := list(c, ""); !slices.Equal(names, []string{"Next", "Later 100%", "Done"}) {
		t.Fatalf("learners = %q", names)
	}
	a.do(c, "PUT", "/me/learners/"+off.ThreadID+"/note", obj{"text": "Beginner"}, http.StatusOK, nil)
	names, items := list(c, "")
	if !slices.Equal(names, []string{"Next", "Later 100%", "Done", "Noted"}) {
		t.Fatalf("learners = %q", names)
	}
	if l := items[0]; l.NextSessionAtEpochMs == nil || l.SessionsDone != 0 || l.UnpaidSessions != 0 || l.LastSessionAtEpochMs != nil {
		t.Errorf("next = %+v", l)
	}
	if l := items[2]; l.ThreadID != past.ThreadID || l.NextSessionAtEpochMs != nil || l.SessionsDone != 1 || l.UnpaidSessions != 1 || l.LastSessionAtEpochMs == nil {
		t.Errorf("done = %+v", l)
	}
	if l := items[3]; l.Note != "Beginner" || l.SessionsDone != 0 || l.NextSessionAtEpochMs != nil {
		t.Errorf("noted = %+v", l)
	}

	a.do(c, "PUT", "/bookings/"+past.ID+"/paid", obj{"paid": true}, http.StatusOK, nil)
	if _, items := list(c, "?q=DON"); len(items) != 1 || items[0].UnpaidSessions != 0 {
		t.Errorf("paid = %+v", items)
	}
	// Not a wildcard.
	if names, _ := list(c, "?q=%25"); !slices.Equal(names, []string{"Later 100%"}) {
		t.Errorf("with a percent sign = %q", names)
	}
	if names, _ := list(c, "?limit=1&offset=1"); !slices.Equal(names, []string{"Later 100%"}) {
		t.Errorf("second page = %q", names)
	}
	for _, u := range []*user{next, a.newCoach()} {
		if names, _ := list(u, ""); len(names) != 0 {
			t.Errorf("someone else sees %q", names)
		}
	}
	a.do(done, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if _, items := list(c, "?q=deleted"); len(items) != 1 || !items[0].AccountDeleted {
		t.Errorf("deleted = %+v", items)
	}
}

func TestCoachReadsTheGoalOfTheirLearner(t *testing.T) {
	a := newAPI(t)
	c, ravi := a.newBookableCoach(), a.newLearner("Ravi")
	thread := a.book(ravi, c, a.slots(c)[0]).ThreadID
	if l := a.learnerOf(c, thread); l.Goal != "" {
		t.Fatalf("goal = %q before there is one", l.Goal)
	}
	save := func(body obj, status int) (p coachee.CoacheeProfile) {
		body["name"], body["location"] = "Ravi", "Delhi"
		a.do(ravi, "PUT", "/me/coachee-profile", body, status, &p)
		return p
	}
	if p := save(obj{"goal": " Run 10 km by June "}, http.StatusOK); p.Goal != "Run 10 km by June" {
		t.Fatalf("saved goal = %q", p.Goal)
	}
	save(obj{"goal": strings.Repeat("é", 300) + "x"}, http.StatusUnprocessableEntity)
	// An app that doesn't know about goals keeps it.
	save(obj{}, http.StatusOK)
	if l := a.learnerOf(c, thread); l.Goal != "Run 10 km by June" {
		t.Errorf("the coach reads %q", l.Goal)
	}
	var listed struct{ Items []learner.Listed }
	a.do(c, "GET", "/me/learners", nil, http.StatusOK, &listed)
	if len(listed.Items) != 1 || listed.Items[0].Goal != "Run 10 km by June" {
		t.Errorf("listed = %+v", listed.Items)
	}
	a.do(c, "PUT", "/me/learners/"+thread+"/note", obj{"text": "x"}, http.StatusOK, nil)
	if p := save(obj{"goal": ""}, http.StatusOK); p.Goal != "" {
		t.Errorf("goal = %q after it was removed", p.Goal)
	}

	save(obj{"goal": "Run 10 km by June"}, http.StatusOK)
	a.do(ravi, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if l := a.learnerOf(c, thread); l.Goal != "" {
		t.Errorf("goal = %q after the account was deleted", l.Goal)
	}
}
