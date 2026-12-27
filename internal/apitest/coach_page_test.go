package apitest

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

// What someone sees who opens a shared link, with or without the app.
func TestCoachPage(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()
	profile := profileBody()
	profile["name"] = `Asha <script>alert("x")</script>`
	a.do(c, "PUT", "/me/coach-profile", profile, http.StatusOK, nil)

	learner := a.newLearner("Ravi")
	a.do(learner, "POST", "/interests", interestBody(c, "Hello"), http.StatusCreated, nil)
	a.do(learner, "POST", "/coaches/"+c.id.String()+"/reviews", obj{"rating": 4}, http.StatusCreated, nil)

	w := a.request(nil, "GET", "/c/"+c.id.String(), nil)
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("status = %d, content type = %q", w.Code, w.Header().Get("Content-Type"))
	}
	for _, want := range []string{
		`href="coachapp://coach/` + c.id.String() + `"`,
		`content="Guitar · ₹800 per session · Online or in person, Sector 57, Gurugram"`,
		`Asha &lt;script&gt;`,
		`★ 4.0 (1)`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page has no %s:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<script") {
		t.Error("the coach's name ended up as HTML")
	}

	for _, path := range []string{"/c/" + uuid.NewString(), "/c/nobody"} {
		w := a.request(nil, "GET", path, nil)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "available") {
			t.Errorf("GET %s: status = %d, body = %s", path, w.Code, w.Body)
		}
	}
}

func TestCoachPageHasTheNextFreeTimes(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	first := time.UnixMilli(a.slots(c)[0]).In(time.FixedZone("IST", 19800))
	page := func() string { return a.request(nil, "GET", "/c/"+c.id.String(), nil).Body.String() }

	if got, want := page(), "<b>"+first.Format("Mon 2 Jan")+"</b> "+first.Format("3"); !strings.Contains(got, want) || !strings.Contains(got, "in IST") {
		t.Errorf("page has no %s:\n%s", want, got)
	}

	profile := profileBody()
	profile["availabilitySet"] = false
	a.do(c, "PUT", "/me/coach-profile", profile, http.StatusOK, nil)
	if got := page(); strings.Contains(got, "free times") {
		t.Errorf("a paused coach's page has times to book:\n%s", got)
	}
}
