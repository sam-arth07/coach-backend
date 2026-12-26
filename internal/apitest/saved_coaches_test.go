package apitest

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"coach-backend/internal/coach"
)

func TestSavedCoaches(t *testing.T) {
	a := newAPI(t)
	first, second, learner := a.newCoach(), a.newCoach(), a.newLearner("Ravi")
	path := func(c *user) string { return "/me/saved-coaches/" + c.id.String() }
	saved := func() []coach.Coach {
		t.Helper()
		var got []coach.Coach
		a.do(learner, "GET", "/me/saved-coaches", nil, http.StatusOK, &got)
		return got
	}
	ids := func() []string {
		t.Helper()
		var got []string
		for _, c := range saved() {
			got = append(got, c.ID)
		}
		return got
	}

	if got := saved(); got == nil || len(got) != 0 {
		t.Fatalf("saved = %#v, want an empty list and not null", got)
	}
	// Saving one again keeps its place.
	for _, c := range []*user{first, second, first} {
		a.do(learner, "PUT", path(c), nil, http.StatusNoContent, nil)
	}
	if got, want := ids(), []string{second.id.String(), first.id.String()}; !slices.Equal(got, want) {
		t.Fatalf("saved = %v, want %v", got, want)
	}

	paused := profileBody()
	paused["availabilitySet"] = false
	a.do(second, "PUT", "/me/coach-profile", paused, http.StatusOK, nil)
	if got := saved(); len(got) != 2 || got[0].AcceptingRequests || !got[1].AcceptingRequests {
		t.Errorf("saved = %+v, want both, the first one paused", got)
	}

	a.do(learner, "DELETE", path(second), nil, http.StatusNoContent, nil)
	a.do(learner, "DELETE", path(second), nil, http.StatusNoContent, nil)
	if got, want := ids(), []string{first.id.String()}; !slices.Equal(got, want) {
		t.Errorf("saved = %v, want %v", got, want)
	}

	a.do(learner, "PUT", "/me/saved-coaches/"+uuid.NewString(), nil, http.StatusNotFound, nil)
	a.do(first, "PUT", path(second), nil, http.StatusForbidden, nil)
	a.do(first, "GET", "/me/saved-coaches", nil, http.StatusForbidden, nil)
	a.do(nil, "GET", "/me/saved-coaches", nil, http.StatusUnauthorized, nil)

	// Gone from both sides once an account is deleted.
	a.do(first, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if n := a.count("saved_coaches"); n != 0 {
		t.Errorf("%d saved coaches left after the coach's account was deleted", n)
	}
	a.do(learner, "PUT", path(second), nil, http.StatusNoContent, nil)
	a.do(learner, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if n := a.count("saved_coaches"); n != 0 {
		t.Errorf("%d saved coaches left after the learner's account was deleted", n)
	}
}

func TestSavedCoachesAreLimited(t *testing.T) {
	a := newAPI(t)
	last, learner := a.newCoach(), a.newLearner("Ravi")
	if _, err := a.pool.Exec(context.Background(), `
		WITH u AS (INSERT INTO users (clerk_user_id, phone_number) SELECT 'saved_' || n, 'saved_' || n FROM generate_series(1, 100) n RETURNING id),
		     p AS (INSERT INTO coach_profiles (user_id, name) SELECT id, 'Coach' FROM u RETURNING user_id)
		INSERT INTO saved_coaches (coachee_user_id, coach_user_id) SELECT $1, user_id FROM p`, learner.id); err != nil {
		t.Fatal(err)
	}
	a.wantCode(learner, "PUT", "/me/saved-coaches/"+last.id.String(), nil, http.StatusConflict, "SAVED_COACHES_FULL")
}
