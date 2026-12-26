package apitest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"coach-backend/internal/learner"
	"coach-backend/internal/practice"
)

func task(text string) obj { return obj{"text": text, "requestId": uuid.NewString()} }

// taskTexts lists the tasks at path, with a check mark in front of those done.
func (a *api) taskTexts(u *user, path string) []string {
	a.t.Helper()
	var got page[practice.Task]
	a.do(u, "GET", path, nil, http.StatusOK, &got)
	texts := make([]string, len(got.Items))
	for i, item := range got.Items {
		texts[i] = item.Text
		if item.DoneAtEpochMs != nil {
			texts[i] = "✓ " + item.Text
		}
	}
	return texts
}

func TestCoachGivesTasksAndTheLearnerDoesThem(t *testing.T) {
	a := newAPI(t)
	c, ravi := a.newBookableCoach(), a.newLearner("Ravi")
	path := "/threads/" + a.book(ravi, c, a.slots(c)[0]).ThreadID + "/practice-tasks"
	a.registerDevice(ravi, "learner-phone")
	a.registerDevice(c, "coach-phone")
	a.sentPushes()
	expect := func(want ...string) {
		t.Helper()
		var got []string
		for _, p := range a.sentPushes() {
			got = append(got, p.device+": "+p.Title+" / "+p.Body)
			if p.Data["type"] != "practice" || !strings.Contains(path, p.Data["threadId"]) {
				t.Errorf("data = %v", p.Data)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("notifications = %q, want %q", got, want)
		}
	}

	var scales, chords practice.Task
	body := task(" Scales, 10 minutes a day ")
	a.do(c, "POST", path, body, http.StatusCreated, &scales)
	a.do(c, "POST", path, body, http.StatusOK, nil) // a retry
	a.do(c, "POST", path, task("Chords"), http.StatusCreated, &chords)
	expect("learner-phone: Asha gave you something to practise / Scales, 10 minutes a day")
	want := []string{"Scales, 10 minutes a day", "Chords"}
	for _, u := range []*user{c, ravi} {
		if got := a.taskTexts(u, path); !slices.Equal(got, want) {
			t.Errorf("tasks = %q, want %q", got, want)
		}
	}
	var own page[practice.OwnTask]
	a.do(ravi, "GET", "/me/practice-tasks?limit=1", nil, http.StatusOK, &own)
	if own.Total != 2 || len(own.Items) != 1 || own.Items[0].CoachName != "Asha" || own.Items[0].ID != scales.ID {
		t.Errorf("the learner's own list = %+v", own)
	}

	tick := func(id string, done bool) {
		t.Helper()
		a.do(ravi, "PUT", "/practice-tasks/"+id+"/done", obj{"done": done}, http.StatusOK, nil)
	}
	tick(scales.ID, true)
	expect()
	if got := a.taskTexts(c, path); !slices.Equal(got, []string{"Chords", "✓ Scales, 10 minutes a day"}) {
		t.Errorf("tasks = %q", got)
	}
	tick(chords.ID, true)
	expect("coach-phone: Ravi finished their practice / 2 tasks done")
	tick(chords.ID, false)
	tick(chords.ID, true)
	expect() // the coach knows
	if got := a.taskTexts(ravi, "/me/practice-tasks"); len(got) != 0 {
		t.Errorf("left to do = %q, want nothing", got)
	}

	a.do(c, "DELETE", "/practice-tasks/"+scales.ID, nil, http.StatusNoContent, nil)
	a.do(c, "DELETE", "/practice-tasks/"+scales.ID, nil, http.StatusNoContent, nil)
	a.do(ravi, "PUT", "/practice-tasks/"+scales.ID+"/done", obj{"done": true}, http.StatusNotFound, nil)
	if got := a.taskTexts(ravi, path); !slices.Equal(got, []string{"✓ Chords"}) {
		t.Errorf("tasks = %q", got)
	}
}

func TestWhoCanChangeTasks(t *testing.T) {
	a := newAPI(t)
	c, ravi, stranger := a.newBookableCoach(), a.newLearner("Ravi"), a.newCoach("COACHEE")
	path := "/threads/" + a.book(ravi, c, a.slots(c)[0]).ThreadID + "/practice-tasks"
	var given practice.Task
	a.do(c, "POST", path, task("Scales"), http.StatusCreated, &given)
	own := "/practice-tasks/" + given.ID

	a.do(ravi, "POST", path, task("x"), http.StatusForbidden, nil)
	a.do(ravi, "DELETE", own, nil, http.StatusForbidden, nil)
	a.do(c, "PUT", own+"/done", obj{"done": true}, http.StatusForbidden, nil)
	a.do(stranger, "GET", path, nil, http.StatusNotFound, nil)
	a.do(stranger, "POST", path, task("x"), http.StatusNotFound, nil)
	a.do(stranger, "PUT", own+"/done", obj{"done": true}, http.StatusNotFound, nil)
	a.do(stranger, "DELETE", own, nil, http.StatusNoContent, nil)
	if got := a.taskTexts(c, path); !slices.Equal(got, []string{"Scales"}) {
		t.Errorf("tasks = %q after a stranger's attempts", got)
	}

	for _, body := range []obj{{"text": "x"}, task(" "), task(strings.Repeat("é", 201))} {
		a.do(c, "POST", path, body, http.StatusUnprocessableEntity, nil)
	}
	a.do(ravi, "PUT", own+"/done", obj{}, http.StatusUnprocessableEntity, nil)

	for i := range 19 {
		a.do(c, "POST", path, task(fmt.Sprint(i)), http.StatusCreated, nil)
	}
	a.wantCode(c, "POST", path, task("x"), http.StatusConflict, "TOO_MANY_TASKS")
	a.do(ravi, "PUT", own+"/done", obj{"done": true}, http.StatusOK, nil)
	a.do(c, "POST", path, task("x"), http.StatusCreated, nil)
}

func TestCoachHearsOnceWhenTasksAreDoneAtTheSameTime(t *testing.T) {
	a := newAPI(t)
	c, ravi := a.newBookableCoach(), a.newLearner("Ravi")
	path := "/threads/" + a.book(ravi, c, a.slots(c)[0]).ThreadID + "/practice-tasks"
	a.registerDevice(c, "coach-phone")
	given := make([]practice.Task, 6)
	for i := range given {
		a.do(c, "POST", path, task(fmt.Sprint(i)), http.StatusCreated, &given[i])
	}
	a.sentPushes()
	var wg sync.WaitGroup
	for _, g := range given {
		wg.Go(func() { a.request(ravi, "PUT", "/practice-tasks/"+g.ID+"/done", obj{"done": true}) })
	}
	wg.Wait()
	if got := a.sentPushes(); len(got) != 1 || got[0].Body != "6 tasks done" {
		t.Errorf("notifications = %+v", got)
	}
}

func TestTasksGoWithEitherAccount(t *testing.T) {
	a := newAPI(t)
	c, ravi, meera := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Meera")
	slots := a.slots(c)
	withRavi := "/threads/" + a.book(ravi, c, slots[0]).ThreadID + "/practice-tasks"
	withMeera := "/threads/" + a.book(meera, c, slots[1]).ThreadID + "/practice-tasks"
	for _, path := range []string{withRavi, withMeera} {
		a.do(c, "POST", path, task("Scales"), http.StatusCreated, nil)
	}

	a.do(ravi, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if got := a.taskTexts(c, withRavi); len(got) != 0 {
		t.Errorf("tasks of a deleted learner = %q", got)
	}
	a.wantCode(c, "POST", withRavi, task("x"), http.StatusConflict, "ACCOUNT_DELETED")
	a.do(c, "DELETE", "/me", nil, http.StatusNoContent, nil)
	if n := a.count("practice_tasks"); n != 0 {
		t.Errorf("%d tasks left, want none", n)
	}
}

func TestCoachSeesHowThePracticeWent(t *testing.T) {
	a := newAPI(t)
	c, ravi, meera := a.newBookableCoach(), a.newLearner("Ravi"), a.newLearner("Meera")
	slots := a.slots(c)
	session := a.book(ravi, c, slots[0])
	a.book(meera, c, slots[1])
	path := "/threads/" + session.ThreadID + "/practice-tasks"
	expect := func(toDo, done int64) {
		t.Helper()
		var listed page[learner.Listed]
		a.do(c, "GET", "/me/learners?q=ravi", nil, http.StatusOK, &listed)
		one := a.learnerOf(c, session.ThreadID)
		for _, l := range []learner.Learner{one, listed.Items[0].Learner} {
			if l.TasksToDo != toDo || l.TasksDone != done {
				t.Errorf("%d to do and %d done, want %d and %d", l.TasksToDo, l.TasksDone, toDo, done)
			}
		}
	}
	expect(0, 0)
	given := make([]practice.Task, 3)
	for i := range given {
		a.do(c, "POST", path, task(fmt.Sprint(i)), http.StatusCreated, &given[i])
	}
	for _, g := range given[:2] {
		a.do(ravi, "PUT", "/practice-tasks/"+g.ID+"/done", obj{"done": true}, http.StatusOK, nil)
	}
	expect(1, 2)
	// One was done before the last session, so the coach has talked about it.
	for _, sql := range []string{
		`UPDATE bookings SET starts_at = now() - interval '2 hours', ends_at = now() - interval '1 hour' WHERE id = '` + session.ID + `'`,
		`UPDATE practice_tasks SET done_at = now() - interval '3 hours' WHERE id = '` + given[0].ID + `'`,
	} {
		if _, err := a.pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	expect(1, 1)
}
