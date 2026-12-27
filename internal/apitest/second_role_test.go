package apitest

import (
	"net/http"
	"testing"

	"coach-backend/internal/coach"
	"coach-backend/internal/coachee"
)

func TestASecondRoleKeepsTheNameAndPhoto(t *testing.T) {
	a := newAPI(t)
	u := a.newUser("COACHEE")
	photo := a.uploadPhoto(u)
	a.do(u, "PUT", "/me/coachee-profile", obj{"name": "Meera", "photoRef": photo, "location": "Gurugram"}, http.StatusOK, nil)

	a.do(u, "POST", "/me/role", obj{"role": "COACH"}, http.StatusOK, nil)
	var c coach.CoachProfile
	a.do(u, "GET", "/me/coach-profile", nil, http.StatusOK, &c)
	if c.Name != "Meera" || c.PhotoRef == nil || *c.PhotoRef != photo || c.PricePerSession != nil || c.AvailabilitySet {
		t.Fatalf("coach profile = %+v", c)
	}
	a.do(nil, "GET", "/coaches/"+u.id.String(), nil, http.StatusNotFound, nil)

	// Changed there, it stays different, also when the app adds the role again.
	a.do(u, "PUT", "/me/coachee-profile", obj{"name": "Meera R", "location": ""}, http.StatusOK, nil)
	a.do(u, "POST", "/me/role", obj{"role": "COACH"}, http.StatusOK, nil)
	a.do(u, "GET", "/me/coach-profile", nil, http.StatusOK, &c)
	if c.Name != "Meera" {
		t.Fatalf("name = %q", c.Name)
	}
}

func TestACoachWhoStartsLearning(t *testing.T) {
	a := newAPI(t)
	for _, tc := range []struct{ name, want string }{
		{"Asha Rao", "Asha Rao"},
		// What the app calls a coach who never gave a name.
		{"Coach", ""},
	} {
		u := a.newUser("COACH")
		body := profileBody()
		body["name"] = tc.name
		a.do(u, "PUT", "/me/coach-profile", body, http.StatusOK, nil)
		a.do(u, "POST", "/me/role", obj{"role": "COACHEE"}, http.StatusOK, nil)
		var p coachee.CoacheeProfile
		a.do(u, "GET", "/me/coachee-profile", nil, http.StatusOK, &p)
		if p.Name != tc.want {
			t.Errorf("%q: name = %q, want %q", tc.name, p.Name, tc.want)
		}
	}
}
