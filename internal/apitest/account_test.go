package apitest

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"coach-backend/internal/coach"
	"coach-backend/internal/jobs"
	"coach-backend/internal/messaging"
)

// leftovers lists every column of every table that still holds needle.
func (a *api) leftovers(needle string) []string {
	a.t.Helper()
	ctx := context.Background()
	rows, err := a.pool.Query(ctx, `SELECT table_name, column_name FROM information_schema.columns
		JOIN information_schema.tables USING (table_schema, table_name)
		WHERE table_schema = 'public' AND table_type = 'BASE TABLE'`)
	if err != nil {
		a.t.Fatal(err)
	}
	var columns [][2]string
	for rows.Next() {
		var c [2]string
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			a.t.Fatal(err)
		}
		columns = append(columns, c)
	}
	if err := rows.Err(); err != nil {
		a.t.Fatal(err)
	}
	var found []string
	for _, c := range columns {
		var n int
		if err := a.pool.QueryRow(ctx, `SELECT count(*) FROM `+c[0]+` WHERE strpos(`+c[1]+`::text, $1) > 0`, needle).Scan(&n); err != nil {
			a.t.Fatal(err)
		}
		if n > 0 {
			found = append(found, c[0]+"."+c[1])
		}
	}
	slices.Sort(found)
	return found
}

// sweepLater runs the background job as if the deletions so far were long ago.
func (a *api) sweepLater() error {
	a.t.Helper()
	if _, err := a.pool.Exec(context.Background(), `UPDATE account_deletions SET requested_at = now() - interval '1 hour'`); err != nil {
		a.t.Fatal(err)
	}
	return a.accounts.Sweep(context.Background())
}

func TestDeletedCoachIsGoneButTheLearnerKeepsTheChat(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	photo := a.uploadPhoto(c)
	body := profileBody()
	body["name"], body["bio"], body["photoRef"], body["galleryRefs"] = "Zubeida", "Zubeida teaches", photo, []string{photo}
	body["certifications"] = []any{obj{"id": "1", "name": "Zubeida's diploma", "issuer": "Trinity"}}
	a.do(c, "PUT", "/me/coach-profile", body, http.StatusOK, nil)
	a.do(learner, "POST", "/interests", interestBody(c, "Hello"), http.StatusCreated, nil)
	session := a.book(learner, c, a.slots(c)[0])
	a.do(learner, "POST", "/coaches/"+c.id.String()+"/reviews", obj{"coacheeName": "Ravi", "rating": 5, "comment": "Good"}, http.StatusCreated, nil)

	a.do(c, "DELETE", "/me", nil, http.StatusNoContent, nil)

	a.do(nil, "GET", "/coaches/"+c.id.String(), nil, http.StatusNotFound, nil)
	var ranked page[coach.Coach]
	a.do(nil, "GET", "/coaches/ranked", nil, http.StatusOK, &ranked)
	if len(ranked.Items) != 0 || len(a.slots(c)) != 0 {
		t.Errorf("deleted coach is still listed or bookable")
	}
	if w := a.request(nil, "GET", photo, nil); w.Code != http.StatusNotFound {
		t.Errorf("photo: status = %d, want 404", w.Code)
	}

	threads := a.threads(learner, "coachee")
	if len(threads) != 1 || threads[0].CoachName != "Deleted account" || !threads[0].AccountDeleted || !threads[0].Unread {
		t.Fatalf("threads = %+v", threads)
	}
	texts := a.messages(learner, threads[0].ID)
	if last := texts[len(texts)-1]; !strings.HasPrefix(last, "Session cancelled: ") || !strings.HasSuffix(last, "This account was deleted.") {
		t.Errorf("last message = %q", last)
	}
	past := a.bookings(learner, "coachee", "past")
	if len(past) != 1 || past[0].ID != session.ID || past[0].Status != "CANCELLED" || past[0].CoachName != "Deleted account" || !past[0].AccountDeleted {
		t.Errorf("past sessions = %+v", past)
	}
	a.wantCode(learner, "POST", "/threads/"+threads[0].ID+"/messages", obj{"text": "Are you there?"}, http.StatusConflict, "ACCOUNT_DELETED")
	a.wantCode(learner, "POST", "/interests", interestBody(c, "Hello?"), http.StatusConflict, "ACCOUNT_DELETED")

	a.do(learner, "POST", "/coaches/"+c.id.String()+"/reviews", obj{"coacheeName": "Ravi", "rating": 1, "comment": "Left"}, http.StatusNotFound, nil)

	if err := a.sweepLater(); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"Zubeida", c.clerkID, photo[1:]} {
		if got := a.leftovers(needle); len(got) != 0 {
			t.Errorf("%q is still in %v", needle, got)
		}
	}
	if n := a.count("reviews"); n != 0 {
		t.Errorf("%d reviews of the deleted coach left", n)
	}
}

func TestDeletedLearnerLeavesNoNameBehind(t *testing.T) {
	a := newAPI(t)
	c, learner, other := a.newBookableCoach(), a.newLearner("Zubeida"), a.newLearner("Meera")
	slot := a.slots(c)[0]
	a.do(learner, "POST", "/interests", interestBody(c, "Hello"), http.StatusCreated, nil)
	a.book(learner, c, slot)
	a.do(learner, "POST", "/coaches/"+c.id.String()+"/reviews", obj{"coacheeName": "x", "rating": 4, "comment": "Good"}, http.StatusCreated, nil)

	a.do(learner, "DELETE", "/me", nil, http.StatusNoContent, nil)

	if threads := a.threads(c, "coach"); len(threads) != 1 || threads[0].CoacheeName != "Deleted account" || !threads[0].AccountDeleted {
		t.Errorf("threads = %+v", threads)
	}
	if got := a.bookings(c, "coach", "upcoming"); len(got) != 0 {
		t.Errorf("upcoming sessions = %+v", got)
	}
	a.book(other, c, slot) // the time is free again
	if r := a.reviews(c); len(r) != 1 || r[0].CoacheeName != "Deleted account" || r[0].Rating != 4 {
		t.Errorf("reviews = %+v", r)
	}
	if err := a.sweepLater(); err != nil {
		t.Fatal(err)
	}
	for _, needle := range []string{"Zubeida", learner.clerkID, "Gurugram"} {
		got := a.leftovers(needle)
		// The coach and the other learner live there too.
		got = slices.DeleteFunc(got, func(c string) bool {
			return needle == "Gurugram" && (c == "coach_profiles.location" || c == "coachee_profiles.location")
		})
		if len(got) != 0 {
			t.Errorf("%q is still in %v", needle, got)
		}
	}
	for _, thread := range a.threads(c, "coach") {
		if thread.CoacheeName == "Meera" && thread.AccountDeleted {
			t.Error("the other learner's conversation is closed too")
		}
	}
}

// The session token outlives the account by up to a minute.
func TestOldSessionCannotBringTheAccountBack(t *testing.T) {
	a := newAPI(t)
	u := a.newLearner("Ravi")
	clerkUsers.down.Store(u.clerkID, true) // Clerk still knows the person
	a.do(u, "DELETE", "/me", nil, http.StatusNoContent, nil)

	a.do(u, "GET", "/me", nil, http.StatusUnauthorized, nil)
	var refused struct{ Code string }
	a.do(u, "DELETE", "/me", nil, http.StatusUnauthorized, &refused)
	if refused.Code != "ACCOUNT_DELETED" {
		t.Errorf("code = %q", refused.Code)
	}
	if n := a.count("users"); n != 1 {
		t.Fatalf("%d users, want only the deleted one", n)
	}

	if err := a.sweepLater(); err == nil {
		t.Error("sweep reported success while Clerk is down")
	}
	if n := a.count("account_deletions"); n != 1 {
		t.Fatalf("%d deletions waiting, want 1", n)
	}
	clerkUsers.down.Delete(u.clerkID)
	if err := a.sweepLater(); err != nil {
		t.Fatal(err)
	}
	if _, gone := clerkUsers.deleted.Load(u.clerkID); !gone || a.count("account_deletions") != 0 {
		t.Error("the deletion wasn't finished")
	}
	a.do(u, "GET", "/me", nil, http.StatusUnauthorized, nil)
	if n := a.count("users"); n != 1 {
		t.Errorf("%d users after the deletion was finished, want 1", n)
	}
}

func TestSweepCatchesAPhotoUploadedDuringTheDeletion(t *testing.T) {
	a := newAPI(t)
	u := a.newLearner("Ravi")
	var link struct{ UploadURL, Ref string }
	a.do(u, "POST", "/media/presign", obj{"contentType": "image/jpeg"}, http.StatusOK, &link)
	a.do(u, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if code := a.put(link.UploadURL, "image/jpeg", photoBytes); code != http.StatusOK {
		t.Fatalf("upload: status = %d", code)
	}

	// Too early: the link may still be used.
	if err := a.accounts.Sweep(context.Background()); err != nil || a.count("account_deletions") != 1 {
		t.Fatalf("sweep finished a fresh deletion, err = %v", err)
	}
	if err := a.sweepLater(); err != nil {
		t.Fatal(err)
	}
	if w := a.request(nil, "GET", link.Ref, nil); w.Code != http.StatusNotFound {
		t.Errorf("late photo: status = %d, want 404", w.Code)
	}
}

func TestLearnerWhoLeavesUnansweredDoesNotLowerTheReplyRate(t *testing.T) {
	a := newAPI(t)
	c := a.newCoach()
	gone := a.newUser("COACHEE") // never saved a profile
	a.newThread(gone, c)
	job := jobs.NewResponsivenessJob(a.pool)
	if n, err := job.Run(context.Background()); err != nil || n != 1 {
		t.Fatalf("job updated %d coaches, err = %v", n, err)
	}

	a.do(gone, "DELETE", "/me", nil, http.StatusNoContent, nil)

	if threads := a.threads(c, "coach"); len(threads) != 1 || threads[0].CoacheeName != "Deleted account" {
		t.Errorf("threads = %+v", threads)
	}
	var stats messaging.ThreadStats
	a.do(c, "GET", "/me/threads/stats", nil, http.StatusOK, &stats)
	if stats.Total != 1 || stats.ReplyRatePercent != nil {
		t.Errorf("stats = %+v, want 1 thread and no reply rate", stats)
	}
	if _, err := job.Run(context.Background()); err != nil || a.count("responsiveness_stats") != 0 {
		t.Errorf("the coach still has a reply rate, err = %v", err)
	}

	answered := a.newLearner("Ravi")
	a.send(c, a.newThread(answered, c).ID, "Hi")
	a.do(answered, "DELETE", "/me", nil, http.StatusNoContent, nil)
	a.do(c, "GET", "/me/threads/stats", nil, http.StatusOK, &stats)
	if stats.ReplyRatePercent == nil || *stats.ReplyRatePercent != 100 {
		t.Errorf("stats = %+v, want the answered one to count", stats)
	}
}

func TestDeletionWhileTheOtherSideCancels(t *testing.T) {
	a := newAPI(t)
	ctx := context.Background()
	c, learner := a.newBookableCoach(), a.newLearner("Ravi")
	slots := a.slots(c)
	first, second := a.book(learner, c, slots[0]), a.book(learner, c, slots[1])

	// The coach's cancellation, stopped halfway.
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) // no-op once committed
	for _, sql := range []string{
		`UPDATE threads SET unread_by_coachee = true WHERE id = $1`,
		`UPDATE bookings SET status = 'CANCELLED', cancelled_by_coach = true WHERE id = $1`,
	} {
		id := first.ID
		if strings.Contains(sql, "threads") {
			id = first.ThreadID
		}
		if _, err := tx.Exec(ctx, sql, id); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		if w := a.request(learner, "DELETE", "/me", nil); w.Code != http.StatusNoContent {
			t.Errorf("deletion: %d %s", w.Code, w.Body)
		}
	})
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := a.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	past := a.bookings(c, "coach", "past")
	if len(past) != 2 {
		t.Fatalf("past sessions = %+v", past)
	}
	for _, b := range past {
		if byCoach := b.CancelledByCoach != nil && *b.CancelledByCoach; b.Status != "CANCELLED" || byCoach != (b.ID == first.ID) {
			t.Errorf("session = %+v, want the first cancelled by the coach and %s by the learner", b, second.ID)
		}
	}
	told := 0
	for _, text := range a.messages(c, first.ThreadID) {
		if strings.HasSuffix(text, "This account was deleted.") {
			told++
		}
	}
	if told != 1 {
		t.Errorf("the coach was told about %d sessions, want only the second", told)
	}
}

func TestBothSidesDeleteAtOnce(t *testing.T) {
	a := newAPI(t)
	for range 5 {
		c, learner := a.newBookableCoach(), a.newLearner("Ravi")
		for _, slot := range a.slots(c)[:3] {
			a.book(learner, c, slot)
		}
		var wg sync.WaitGroup
		for _, u := range []*user{c, learner} {
			wg.Go(func() {
				if w := a.request(u, "DELETE", "/me", nil); w.Code != http.StatusNoContent {
					t.Errorf("deletion: %d %s", w.Code, w.Body)
				}
			})
		}
		wg.Wait()
	}
}

// Bookings, messages and both deletions at once: whatever wins, nobody is left
// with a session with someone who is gone, and nothing deadlocks.
func TestDeletionWhileOthersWrite(t *testing.T) {
	a := newAPI(t)
	c := a.newBookableCoach()
	slots := a.slots(c)
	learners := make([]*user, 6)
	for i := range learners {
		learners[i] = a.newLearner("Learner")
		a.book(learners[i], c, slots[i])
	}
	var wg sync.WaitGroup
	for i, l := range learners {
		wg.Go(func() {
			if w := a.request(l, "POST", "/bookings", bookingBody(c, slots[10+i])); w.Code >= 500 {
				t.Errorf("booking: %d %s", w.Code, w.Body)
			}
		})
	}
	wg.Go(func() {
		if w := a.request(learners[0], "DELETE", "/me", nil); w.Code >= 500 {
			t.Errorf("learner deletion: %d %s", w.Code, w.Body)
		}
	})
	wg.Go(func() {
		if w := a.request(c, "DELETE", "/me", nil); w.Code != http.StatusNoContent {
			t.Errorf("coach deletion: %d %s", w.Code, w.Body)
		}
	})
	wg.Wait()
	var n int
	if err := a.pool.QueryRow(context.Background(), `SELECT count(*) FROM bookings WHERE status = 'CONFIRMED'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d confirmed sessions with a deleted coach, err = %v", n, err)
	}
}
