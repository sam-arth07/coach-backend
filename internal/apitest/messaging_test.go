package apitest

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"coach-backend/internal/messaging"
	"coach-backend/internal/platform/db/dbtest"
)

func (a *api) messagesAfter(u *user, threadID, after string) []messaging.QueryMessage {
	a.t.Helper()
	var msgs []messaging.QueryMessage
	a.do(u, "GET", "/threads/"+threadID+"/messages?after="+after, nil, http.StatusOK, &msgs)
	return msgs
}

func (a *api) send(u *user, threadID, text string) (m messaging.QueryMessage) {
	a.t.Helper()
	a.do(u, "POST", "/threads/"+threadID+"/messages", obj{"text": text}, http.StatusCreated, &m)
	return m
}

func (a *api) newThread(learner, c *user) (th messaging.QueryThread) {
	a.t.Helper()
	a.do(learner, "POST", "/threads", obj{"coachId": c.id, "firstMessage": "hi"}, http.StatusCreated, &th)
	return th
}

func TestOpenChatFetchesOnlyNewMessages(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")
	th := a.newThread(learner, c)
	a.send(learner, th.ID, "are you there?")
	shown := a.messagesAfter(learner, th.ID, "")
	own := shown[len(shown)-1]

	if got := a.messagesAfter(learner, th.ID, own.ID); len(got) != 0 {
		t.Fatalf("nothing new, but got %+v", got)
	}
	a.send(c, th.ID, "yes")
	if sent := a.threads(learner, "coachee"); !sent[0].Unread {
		t.Error("the coach's reply isn't flagged as unread")
	}
	if got := a.messagesAfter(learner, th.ID, own.ID); len(got) != 1 || got[0].Text != "yes" || !got[0].SenderIsCoach {
		t.Fatalf("messages after %q = %+v, want only the reply", own.Text, got)
	}
	if sent := a.threads(learner, "coachee"); sent[0].Unread {
		t.Error("the reply was fetched in the open chat but is still unread")
	}

	other := a.newThread(a.newLearner("Meera"), c)
	foreign := a.send(c, other.ID, "for Meera")
	for _, bad := range []string{"nonsense", uuid.NewString(), foreign.ID} {
		a.do(learner, "GET", "/threads/"+th.ID+"/messages?after="+bad, nil, http.StatusUnprocessableEntity, nil)
	}
}

// Sending isn't reading: a reply that crossed with the sender's own message
// hasn't been shown to them yet.
func TestSendingKeepsUnseenReplyUnread(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")
	th := a.newThread(learner, c)

	a.send(c, th.ID, "reply")
	a.send(learner, th.ID, "crossed with it")

	if sent := a.threads(learner, "coachee"); !sent[0].Unread {
		t.Error("the learner's own message cleared the coach's unseen reply")
	}
	if inbox := a.threads(c, "coach"); !inbox[0].Unread {
		t.Error("the learner's message isn't flagged for the coach")
	}
}

// A reader that polls with a cursor while both sides write must end up with
// every message exactly once, in the order everyone else sees.
func TestPollingNeverSkipsConcurrentMessages(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")
	th := a.newThread(learner, c)

	const perWriter = 25
	writers := []*user{c, learner, c, learner}
	var wg sync.WaitGroup
	for w, u := range writers {
		wg.Go(func() {
			for i := range perWriter {
				if w := a.request(u, "POST", "/threads/"+th.ID+"/messages", obj{"text": fmt.Sprintf("%d-%d", w, i)}); w.Code != http.StatusCreated {
					t.Errorf("send: status = %d, body = %s", w.Code, w.Body)
				}
			}
		})
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	var polled []string
	cursor := ""
	poll := func() {
		for _, m := range a.messagesAfter(learner, th.ID, cursor) {
			polled = append(polled, m.Text)
			cursor = m.ID
		}
	}
	for writing := true; writing; {
		select {
		case <-done:
			writing = false
		default:
		}
		poll()
	}

	if want := a.messages(c, th.ID); len(want) != 1+len(writers)*perWriter || !slices.Equal(polled, want) {
		t.Errorf("polled %d messages %q\nwant %d %q", len(polled), polled, len(want), want)
	}
}

// Migration 12 must number the messages a database already holds, and go on from there.
func TestMessageOrderMigrationNumbersExistingMessages(t *testing.T) {
	t.Parallel()
	const target = "000012_message_order"
	pool := dbtest.NewEmpty(t)
	for _, name := range dbtest.Migrations(t) {
		if name == target {
			break
		}
		dbtest.Apply(t, pool, name+".up.sql")
	}
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`
		INSERT INTO users (id, clerk_user_id, phone_number) VALUES
			('00000000-0000-0000-0000-000000000001', 'coach', '1'),
			('00000000-0000-0000-0000-000000000002', 'learner', '2');
		INSERT INTO coach_profiles (user_id) VALUES ('00000000-0000-0000-0000-000000000001');
		INSERT INTO threads (id, coach_user_id, coachee_user_id) VALUES
			('00000000-0000-0000-0000-000000000003', '00000000-0000-0000-0000-000000000001', '00000000-0000-0000-0000-000000000002');
		INSERT INTO messages (thread_id, sender_is_coach, text, sent_at) VALUES
			('00000000-0000-0000-0000-000000000003', true, 'second', now() - interval '1 day'),
			('00000000-0000-0000-0000-000000000003', false, 'first', now() - interval '2 days');`)
	insertThird := `INSERT INTO messages (thread_id, sender_is_coach, text) VALUES ('00000000-0000-0000-0000-000000000003', false, 'third')`

	dbtest.Apply(t, pool, target+".up.sql")
	exec(insertThird)

	var texts []string
	if err := pool.QueryRow(ctx, `SELECT array_agg(text ORDER BY seq) FROM messages`).Scan(&texts); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(texts, []string{"first", "second", "third"}) {
		t.Errorf("order = %q", texts)
	}
	dbtest.Apply(t, pool, target+".down.sql")
	exec(insertThird)
}

func TestCoachThreadStats(t *testing.T) {
	a := newAPI(t)
	c, other := a.newCoach(), a.newCoach()
	stats := func() (s messaging.ThreadStats) {
		a.do(c, "GET", "/me/threads/stats", nil, http.StatusOK, &s)
		return s
	}

	if got := stats(); got.Total != 0 || got.ReplyRatePercent != nil {
		t.Errorf("without threads = %+v, want no reply rate", got)
	}

	first := a.newThread(a.newLearner("Ravi"), c)
	a.newThread(a.newLearner("Mira"), c)
	a.newThread(a.newLearner("Zoya"), c)
	a.newThread(a.newLearner("Ravi"), other)
	a.messages(c, first.ID)
	a.send(c, first.ID, "one")
	a.send(c, first.ID, "two") // a second reply doesn't count twice

	got := stats()
	if got.Total != 3 || got.Unread != 2 || got.Replied != 1 || got.ReplyRatePercent == nil || *got.ReplyRatePercent != 33 {
		t.Errorf("stats = %+v, want 3 total, 2 unread, 1 replied, 33%%", got)
	}

	a.do(nil, "GET", "/me/threads/stats", nil, http.StatusUnauthorized, nil)
	a.do(a.newLearner("Ravi"), "GET", "/me/threads/stats", nil, http.StatusForbidden, nil)
}

func TestRetriedMessageIsSentOnce(t *testing.T) {
	a := newAPI(t)
	c, learner := a.newCoach(), a.newLearner("Ravi")
	th := a.newThread(learner, c)
	path := "/threads/" + th.ID + "/messages"
	body := obj{"text": "Is Saturday free?", "requestId": uuid.NewString()}

	var first, again messaging.QueryMessage
	a.do(learner, "POST", path, body, http.StatusCreated, &first)
	a.do(c, "GET", path, nil, http.StatusOK, nil)
	a.send(c, th.ID, "Yes")
	a.do(learner, "POST", path, body, http.StatusOK, &again)

	if again != first {
		t.Errorf("retry returned %+v, want %+v", again, first)
	}
	// The retry must not look like a new message in either inbox.
	if inbox := a.threads(c, "coach"); inbox[0].Unread || inbox[0].LastMessagePreview != "Yes" {
		t.Errorf("coach inbox after the retry = %+v", inbox)
	}

	// The coach's ids are their own.
	a.do(c, "POST", path, body, http.StatusCreated, nil)
	a.do(learner, "POST", path, obj{"text": "x", "requestId": "nope"}, http.StatusUnprocessableEntity, nil)
}

func TestRetriedInterestIsSentOnce(t *testing.T) {
	a := newAPI(t)
	c, other, learner := a.newCoach(), a.newCoach(), a.newLearner("Ravi")
	body := interestBody(c, "hi")
	body["requestId"] = uuid.NewString()

	const n = 8
	codes := make([]int, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { codes[i] = a.request(learner, "POST", "/interests", body).Code })
	}
	wg.Wait()

	slices.Sort(codes)
	if codes[0] != http.StatusOK || codes[n-2] != http.StatusOK || codes[n-1] != http.StatusCreated {
		t.Errorf("statuses = %v, want one 201 and the rest 200", codes)
	}
	if in, msg := a.count("interests"), a.count("messages"); in != 1 || msg != 1 {
		t.Errorf("interests, messages = %d, %d; want 1, 1", in, msg)
	}

	body["coachId"] = other.id
	a.do(learner, "POST", "/interests", body, http.StatusCreated, nil)
}
