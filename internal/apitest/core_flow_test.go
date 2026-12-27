package apitest

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"coach-backend/internal/coach"
	"coach-backend/internal/messaging"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/dbtest"
	"coach-backend/internal/review"
)

// A new database gets its categories from the migrations, not from cmd/seed.
func TestNewDatabaseHasCategories(t *testing.T) {
	a := newAPI(t)
	var got []coach.Category
	a.do(nil, "GET", "/categories", nil, http.StatusOK, &got)
	if len(got) != 7 || !slices.ContainsFunc(got, func(c coach.Category) bool { return c.ID == "music" && c.Name == "Music" }) {
		t.Errorf("GET /categories = %+v, want the 7 default categories", got)
	}
}

func TestSavedCoachProfileIsListed(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()

	var mine coach.CoachProfile
	a.do(c, "GET", "/me/coach-profile", nil, http.StatusOK, &mine)
	if mine.Subcategory == nil || *mine.Subcategory != "Guitar" ||
		mine.DeliveryMode == nil || *mine.DeliveryMode != "BOTH" || mine.Location != "Sector 57, Gurugram" {
		t.Errorf("saved profile lost fields: %+v", mine)
	}

	for _, path := range []string{"/coaches", "/coaches/ranked", "/coaches?categoryId=music", "/coaches/search?q=guitar"} {
		var p page[coach.Coach]
		a.do(nil, "GET", path, nil, http.StatusOK, &p)
		if len(p.Items) != 1 || p.Items[0].ID != c.id.String() {
			t.Fatalf("GET %s = %+v, want the saved coach", path, p)
		}
		if got := p.Items[0]; got.DeliveryMode != "BOTH" || got.Location != "Sector 57, Gurugram" {
			t.Errorf("GET %s: deliveryMode, location = %q, %q", path, got.DeliveryMode, got.Location)
		}
	}
}

func TestSearchFindsACoachByWhatTheyWrite(t *testing.T) {
	a := newAPI(t)
	guitar, singing := a.newCoach(), a.newCoach()
	body := profileBody()
	body["name"], body["subcategory"], body["bio"] = "Mira", "Singing", "I also play the guitar."
	a.do(singing, "PUT", "/me/coach-profile", body, http.StatusOK, nil)

	found := func(query string) (ids []string) {
		var p page[coach.Coach]
		a.do(nil, "GET", "/coaches/search?"+query, nil, http.StatusOK, &p)
		for _, c := range p.Items {
			ids = append(ids, c.ID)
		}
		return ids
	}
	for query, want := range map[string][]string{
		"q=guitar+lessons":           {guitar.id.String(), singing.id.String()},
		"q=guitar&limit=1&offset=1":  {singing.id.String()},
		"q=singer":                   {singing.id.String()},
		"q=singing+music+with+piano": {singing.id.String()},
		"q=chess":                    nil,
	} {
		if got := found(query); !slices.Equal(got, want) {
			t.Errorf("search %s = %v, want %v", query, got, want)
		}
	}
	a.do(nil, "GET", "/coaches/search", nil, http.StatusUnprocessableEntity, nil)
}

func TestCoachProfileOptionalFields(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()

	bad := profileBody()
	bad["deliveryMode"] = "TELEPATHY"
	a.do(c, "PUT", "/me/coach-profile", bad, http.StatusUnprocessableEntity, nil)

	// A client that doesn't know these fields leaves them out. That must not
	// clear them, or an unrelated edit would unlist the coach.
	partial := profileBody()
	partial["bio"] = "New bio"
	delete(partial, "deliveryMode")
	delete(partial, "subcategory")
	delete(partial, "location")
	var kept coach.Coach
	a.do(c, "PUT", "/me/coach-profile", partial, http.StatusOK, nil)
	a.do(nil, "GET", "/coaches/"+c.id.String(), nil, http.StatusOK, &kept)
	if kept.Bio != "New bio" || kept.DeliveryMode != "BOTH" || kept.Location != "Sector 57, Gurugram" ||
		kept.Subcategory == nil || *kept.Subcategory != "Guitar" {
		t.Errorf("after a save without the fields: %+v", kept)
	}

	// Clearing the fields unlists the coach. location must come back as "",
	// since null fails to decode in the app.
	cleared := profileBody()
	cleared["subcategory"], cleared["location"] = "  ", ""
	for _, empty := range []any{nil, ""} {
		a.do(c, "PUT", "/me/coach-profile", profileBody(), http.StatusOK, nil)
		cleared["deliveryMode"] = empty
		var got obj
		a.do(c, "PUT", "/me/coach-profile", cleared, http.StatusOK, &got)
		if got["deliveryMode"] != nil || got["subcategory"] != nil || got["location"] != "" {
			t.Errorf("profile cleared with %#v = %v", empty, got)
		}
	}
	a.do(nil, "GET", "/coaches/"+c.id.String(), nil, http.StatusNotFound, nil)
}

func TestPausedCoachIsHiddenButKeepsChats(t *testing.T) {
	a := newAPI(t)
	c, regular, newcomer := a.newCoach(), a.newLearner("Ravi"), a.newLearner("Mira")
	if _, err := a.pool.Exec(context.Background(), `UPDATE coach_profiles SET is_featured = true`); err != nil {
		t.Fatal(err)
	}
	a.do(regular, "POST", "/interests", interestBody(c, "hi"), http.StatusCreated, nil)

	listed := func() (counts []int) {
		for _, path := range []string{"/coaches", "/coaches/ranked", "/coaches?categoryId=music", "/coaches/search?q=guitar"} {
			var p page[coach.Coach]
			a.do(nil, "GET", path, nil, http.StatusOK, &p)
			counts = append(counts, len(p.Items), p.Total)
		}
		var featured []coach.Coach
		a.do(nil, "GET", "/coaches/featured", nil, http.StatusOK, &featured)
		return append(counts, len(featured))
	}
	setAccepting := func(on bool) {
		body := profileBody()
		body["availabilitySet"] = on
		a.do(c, "PUT", "/me/coach-profile", body, http.StatusOK, nil)
		var got coach.Coach
		a.do(nil, "GET", "/coaches/"+c.id.String(), nil, http.StatusOK, &got)
		if got.AcceptingRequests != on {
			t.Errorf("acceptingRequests = %v, want %v", got.AcceptingRequests, on)
		}
	}

	setAccepting(false)
	if got := listed(); slices.Max(got) != 0 {
		t.Errorf("a paused coach is still listed: %v", got)
	}

	start := obj{"coachId": c.id, "firstMessage": "hello"}
	var refused apierror.Error
	a.do(newcomer, "POST", "/interests", interestBody(c, "hello"), http.StatusConflict, &refused)
	if refused.Code != "COACH_NOT_ACCEPTING" {
		t.Errorf("code = %q", refused.Code)
	}
	a.do(newcomer, "POST", "/threads", start, http.StatusConflict, nil)
	if in, th := a.count("interests"), a.count("threads"); in != 1 || th != 1 {
		t.Errorf("interests, threads = %d, %d; want only the earlier ones", in, th)
	}

	// Someone the coach already talks to isn't a new coachee.
	a.do(regular, "POST", "/threads", start, http.StatusOK, nil)
	a.do(c, "POST", "/threads/"+a.threads(c, "coach")[0].ID+"/messages", obj{"text": "still here"}, http.StatusCreated, nil)

	setAccepting(true)
	if got := listed(); slices.Min(got) != 1 {
		t.Errorf("after resuming, listed = %v, want 1 everywhere", got)
	}
	a.do(newcomer, "POST", "/interests", interestBody(c, "hello"), http.StatusCreated, nil)
}

func TestInterestReachesBothInboxes(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")

	a.do(learner, "POST", "/interests", interestBody(c, "Do you take beginners?"), http.StatusCreated, nil)

	inbox := a.threads(c, "coach")
	if len(inbox) != 1 || inbox[0].CoacheeName != "Ravi" || inbox[0].LastMessagePreview != "Do you take beginners?" || !inbox[0].Unread {
		t.Fatalf("coach inbox = %+v", inbox)
	}
	sent := a.threads(learner, "coachee")
	if len(sent) != 1 || sent[0].ID != inbox[0].ID || sent[0].Unread {
		t.Fatalf("learner inbox = %+v", sent)
	}
	if got := a.messages(c, inbox[0].ID); !slices.Equal(got, []string{"Do you take beginners?"}) {
		t.Errorf("messages = %q", got)
	}
}

func TestRepeatMessagesAppendToOneThread(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")

	start := func(text string, wantStatus int) (th messaging.QueryThread) {
		a.do(learner, "POST", "/threads", obj{"coachId": c.id, "firstMessage": text}, wantStatus, &th)
		return th
	}
	first := start("one", http.StatusCreated)
	a.messages(c, first.ID) // the coach reads it, then replies
	a.do(c, "POST", "/threads/"+first.ID+"/messages", obj{"text": "reply"}, http.StatusCreated, nil)

	second := start("two", http.StatusOK)
	a.do(learner, "POST", "/interests", interestBody(c, "three"), http.StatusCreated, nil)

	if second.ID != first.ID || second.LastMessagePreview != "two" {
		t.Errorf("second POST /threads = %+v, want thread %s with the new preview", second, first.ID)
	}
	inbox := a.threads(c, "coach")
	if len(inbox) != 1 || !inbox[0].Unread || inbox[0].LastMessagePreview != "three" {
		t.Errorf("coach inbox = %+v", inbox)
	}
	// Writing from the coach's page isn't reading the chat, so the coach's
	// reply must still be flagged as unread.
	if sent := a.threads(learner, "coachee"); len(sent) != 1 || !sent[0].Unread {
		t.Errorf("learner inbox = %+v, want the coach's reply still unread", sent)
	}
	if got := a.messages(learner, first.ID); !slices.Equal(got, []string{"one", "reply", "two", "three"}) {
		t.Errorf("messages = %q", got)
	}
}

func TestConcurrentInterestsShareOneThread(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")

	const n = 10
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { codes[i] = a.request(learner, "POST", "/interests", interestBody(c, "hi")).Code })
	}
	wg.Wait()

	for _, code := range codes {
		if code != http.StatusCreated {
			t.Fatalf("statuses = %v, want all 201", codes)
		}
	}
	if th, msg, in := a.count("threads"), a.count("messages"), a.count("interests"); th != 1 || msg != n || in != n {
		t.Errorf("threads, messages, interests = %d, %d, %d; want 1, %d, %d", th, msg, in, n, n)
	}
}

// If the message can't be delivered, the lead must not be left behind.
func TestInterestIsAllOrNothing(t *testing.T) {
	a := newAPI(t)
	both := a.newCoach("COACHEE")

	a.do(both, "POST", "/interests", interestBody(both, "hello me"), http.StatusUnprocessableEntity, nil)

	learner := a.newLearner("Ravi")
	if _, err := a.pool.Exec(context.Background(), `ALTER TABLE messages ADD CHECK (text <> 'boom')`); err != nil {
		t.Fatal(err)
	}
	a.do(learner, "POST", "/interests", interestBody(both, "boom"), http.StatusInternalServerError, nil)

	if in, th := a.count("interests"), a.count("threads"); in != 0 || th != 0 {
		t.Errorf("interests, threads = %d, %d; want none", in, th)
	}
}

func TestInterestAccess(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()
	a.do(nil, "POST", "/interests", interestBody(c, "hi"), http.StatusUnauthorized, nil)
	a.do(a.newUser("COACH"), "POST", "/interests", interestBody(c, "hi"), http.StatusForbidden, nil)
	a.do(a.newLearner("Ravi"), "POST", "/interests", interestBody(&user{id: uuid.New()}, "hi"), http.StatusNotFound, nil)
}

func TestReviewRequiresContact(t *testing.T) {
	a := newAPI(t)
	c, other, learner := a.newCoach(), a.newCoach(), a.newLearner("Ravi")
	a.do(learner, "POST", "/interests", interestBody(other, "hi"), http.StatusCreated, nil)

	var got apierror.Error
	a.do(learner, "POST", "/coaches/"+c.id.String()+"/reviews", obj{"rating": 5}, http.StatusForbidden, &got)
	if got.Code != "FORBIDDEN" || got.Message == "" {
		t.Errorf("error body = %+v", got)
	}
	// The coach shares the thread, but that must not let them review themselves.
	a.do(other, "POST", "/coaches/"+other.id.String()+"/reviews", obj{"rating": 5}, http.StatusForbidden, nil)
	if n := a.count("reviews"); n != 0 {
		t.Errorf("reviews = %d, want 0", n)
	}
}

func TestOneReviewPerLearnerUnderProfileName(t *testing.T) {
	a := newAPI(t)
	c, learner, second := a.newCoach(), a.newLearner("Ravi"), a.newLearner("")
	path := "/coaches/" + c.id.String() + "/reviews"
	for _, u := range []*user{learner, second} {
		a.do(u, "POST", "/interests", interestBody(c, "hi"), http.StatusCreated, nil)
	}

	// "You" is what the app sends as the name.
	a.do(learner, "POST", path, obj{"coacheeName": "You", "rating": 2, "comment": "meh"}, http.StatusCreated, nil)
	a.do(learner, "POST", path, obj{"coacheeName": "You", "rating": 5, "comment": "great"}, http.StatusOK, nil)

	got := a.reviews(c)
	if len(got) != 1 || got[0].CoacheeName != "Ravi" || got[0].Rating != 5 || got[0].Comment != "great" {
		t.Fatalf("reviews = %+v, want one edited review by Ravi", got)
	}

	a.do(learner, "PUT", "/me/coachee-profile", obj{"name": "Ravi K", "location": ""}, http.StatusOK, nil)
	if got := a.reviews(c); got[0].CoacheeName != "Ravi K" {
		t.Errorf("name after rename = %q, want Ravi K", got[0].CoacheeName)
	}

	a.do(second, "POST", path, obj{"coacheeName": "You", "rating": 4}, http.StatusCreated, nil)
	if got := a.reviews(c); len(got) != 2 || got[0].CoacheeName != "Learner" {
		t.Errorf("reviews = %+v, want a second one by an unnamed learner", got)
	}
	var listed coach.Coach
	a.do(nil, "GET", "/coaches/"+c.id.String(), nil, http.StatusOK, &listed)
	if listed.RatingCount != 2 || listed.Rating == nil || *listed.Rating != 4.5 {
		t.Errorf("rating, count = %v, %d; want 4.5, 2", listed.Rating, listed.RatingCount)
	}
}

// Migration 11 must apply to a database that already holds duplicate reviews,
// and its down migration must bring them back.
func TestReviewMigrationKeepsDuplicates(t *testing.T) {
	t.Parallel()
	const target = "000011_reviews_one_per_coachee"
	pool := dbtest.NewEmpty(t)
	for _, name := range dbtest.Migrations(t) {
		if name == target {
			break
		}
		dbtest.Apply(t, pool, name+".up.sql")
	}
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		INSERT INTO users (id, clerk_user_id, phone_number) VALUES
			('00000000-0000-0000-0000-000000000001', 'coach', '1'),
			('00000000-0000-0000-0000-000000000002', 'learner', '2');
		INSERT INTO coach_profiles (user_id) VALUES ('00000000-0000-0000-0000-000000000001');
		INSERT INTO reviews (coach_user_id, coachee_user_id, coachee_name, rating, created_at) VALUES
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000002', 'You', 1, now() - interval '2 days'),
			('00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000002', 'You', 4, now()),
			('00000000-0000-0000-0000-000000000001', NULL, 'Seed', 5, now()),
			('00000000-0000-0000-0000-000000000001', NULL, 'Seed', 5, now());`); err != nil {
		t.Fatal(err)
	}

	ratings := func() (out []int32) {
		if err := pool.QueryRow(ctx, `SELECT array_agg(rating ORDER BY rating) FROM reviews`).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	dbtest.Apply(t, pool, target+".up.sql")
	if got := ratings(); !slices.Equal(got, []int32{4, 5, 5}) {
		t.Errorf("ratings after up = %v, want the newest duplicate plus both anonymous rows", got)
	}
	dbtest.Apply(t, pool, target+".down.sql")
	if got := ratings(); !slices.Equal(got, []int32{1, 4, 5, 5}) {
		t.Errorf("ratings after down = %v, want all four back", got)
	}
}

func TestCoachAnswersAReview(t *testing.T) {
	a := newAPI(t)
	c, learner, other := a.newCoach(), a.newLearner("Ravi"), a.newCoach()
	path := "/coaches/" + c.id.String() + "/reviews"
	a.do(learner, "POST", "/interests", interestBody(c, "hi"), http.StatusCreated, nil)
	a.do(learner, "POST", path, obj{"rating": 4, "comment": "Patient"}, http.StatusCreated, nil)
	got := a.reviews(c)[0]
	if got.Reply != nil {
		t.Fatalf("a new review has the answer %q", *got.Reply)
	}
	answer := "/me/reviews/" + got.ID + "/reply"

	to := func(rating int, comment, reply string) obj {
		return obj{"reply": reply, "rating": rating, "comment": comment}
	}

	a.do(c, "PUT", answer, to(4, "Patient", "  Thank you, Ravi!\n"), http.StatusNoContent, nil)
	if got := a.reviews(c)[0]; got.Reply == nil || *got.Reply != "Thank you, Ravi!" {
		t.Errorf("review = %+v, want it answered", got)
	}
	// Sending the same review again changes nothing, but a new text needs a new answer.
	a.do(learner, "POST", path, obj{"rating": 4, "comment": "Patient"}, http.StatusOK, &got)
	if got.Reply == nil {
		t.Error("the answer is gone although the review is the same")
	}
	a.do(learner, "POST", path, obj{"rating": 1, "comment": "Never on time"}, http.StatusOK, nil)
	if got := a.reviews(c)[0]; got.Reply != nil {
		t.Errorf("%q is still the answer to a review that was rewritten", *got.Reply)
	}

	a.wantCode(c, "PUT", answer, to(4, "Patient", "Thank you!"), http.StatusConflict, "REVIEW_CHANGED")
	if got := a.reviews(c)[0]; got.Reply != nil {
		t.Errorf("%q was written for the review as it was before", *got.Reply)
	}
	a.do(c, "PUT", answer, to(1, "Never on time", "Sorry about that"), http.StatusNoContent, nil)
	a.do(c, "PUT", answer, to(1, "Never on time", " "), http.StatusNoContent, nil)
	if got := a.reviews(c)[0]; got.Reply != nil {
		t.Errorf("answer after taking it back = %q", *got.Reply)
	}
	for _, u := range []*user{learner, other} {
		a.do(u, "PUT", answer, to(1, "Never on time", "Not mine"), http.StatusNotFound, nil)
	}
	a.do(c, "PUT", "/me/reviews/nonsense/reply", to(1, "Never on time", "x"), http.StatusNotFound, nil)
	a.do(c, "PUT", answer, obj{"reply": "Sorry"}, http.StatusUnprocessableEntity, nil)
	a.do(c, "PUT", answer, to(1, "Never on time", strings.Repeat("é", 1001)), http.StatusUnprocessableEntity, nil)
	a.do(nil, "PUT", answer, to(1, "Never on time", "x"), http.StatusUnauthorized, nil)
}

func TestOwnReviewCanBeReadBack(t *testing.T) {
	a := newAPI(t)
	c, learner, other := a.newCoach(), a.newLearner("Ravi"), a.newLearner("Mira")
	path := "/coaches/" + c.id.String() + "/reviews"
	mine := func(u *user) *review.Review {
		var got struct{ Review *review.Review }
		a.do(u, "GET", path+"/mine", nil, http.StatusOK, &got)
		return got.Review
	}

	if got := mine(learner); got != nil {
		t.Errorf("before reviewing = %+v, want none", got)
	}
	a.do(learner, "POST", "/interests", interestBody(c, "hi"), http.StatusCreated, nil)
	a.do(learner, "POST", path, obj{"rating": 4, "comment": "Patient"}, http.StatusCreated, nil)

	if got := mine(learner); got == nil || got.Rating != 4 || got.Comment != "Patient" || got.CoacheeName != "Ravi" {
		t.Errorf("own review = %+v", got)
	}
	if got := mine(other); got != nil {
		t.Errorf("someone else's review came back: %+v", got)
	}
	a.do(nil, "GET", path+"/mine", nil, http.StatusUnauthorized, nil)
}
