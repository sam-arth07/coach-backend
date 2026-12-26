// Package practice is what a coach gives a learner to do between sessions, and
// what the learner has done of it. It owns practice_tasks, which belong to a
// conversation, and only reads threads.
package practice

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// maxOpen is how many tasks a learner can have to do with one coach.
const maxOpen = 20

var (
	errThreadNotFound = apierror.NotFound("conversation not found")
	errTaskNotFound   = apierror.NotFound("this task was removed")
	errOnlyCoach      = apierror.Forbidden("only the coach can change the tasks")
	errOnlyLearner    = apierror.Forbidden("only the coachee can tick off a task")
	errAccountDeleted = apierror.New(http.StatusConflict, "ACCOUNT_DELETED", "this account was deleted")
	errTooMany        = apierror.New(http.StatusConflict, "TOO_MANY_TASKS", fmt.Sprintf("there are %d tasks to do already", maxOpen))
)

// Task is one thing to practise, as both sides see it.
type Task struct {
	ID       string `json:"id"`
	ThreadID string `json:"threadId"`
	Text     string `json:"text"`
	// DoneAtEpochMs is null until the learner ticks it off.
	DoneAtEpochMs *int64 `json:"doneAtEpochMs"`
}

// OwnTask is a task in the learner's list of what all their coaches gave them.
type OwnTask struct {
	Task
	CoachName string `json:"coachName"`
}

// Notifier tells the other side, inside the transaction that makes the change.
// Implemented by internal/notification.
type Notifier interface {
	PracticeAdded(ctx context.Context, tx pgx.Tx, t sqlcgen.GetPracticeThreadRow, text string) error
	PracticeDone(ctx context.Context, tx pgx.Tx, t sqlcgen.GetPracticeThreadRow, tasks int64) error
}

type Repository struct {
	pool     *pgxpool.Pool
	q        *sqlcgen.Queries
	notifier Notifier
}

func NewRepository(pool *pgxpool.Pool, notifier Notifier) *Repository {
	return &Repository{pool: pool, q: sqlcgen.New(pool), notifier: notifier}
}

// List returns a page of the tasks of a conversation and how many there are.
func (r *Repository) List(ctx context.Context, userID, threadID uuid.UUID, limit, offset int32) ([]Task, int64, error) {
	if _, _, err := thread(ctx, r.q, userID, threadID, errThreadNotFound); err != nil {
		return nil, 0, err
	}
	rows, err := r.q.ListPracticeTasks(ctx, sqlcgen.ListPracticeTasksParams{ThreadID: threadID, LimitCount: limit, OffsetCount: offset})
	if err != nil {
		return nil, 0, fmt.Errorf("list practice tasks: %w", err)
	}
	counts, err := r.q.CountPracticeTasks(ctx, threadID)
	if err != nil {
		return nil, 0, fmt.Errorf("count practice tasks: %w", err)
	}
	tasks := make([]Task, len(rows))
	for i, row := range rows {
		tasks[i] = toTask(row)
	}
	return tasks, counts.Total, nil
}

// ListOpen returns a page of what a learner has left to do for all their
// coaches, and how much that is.
func (r *Repository) ListOpen(ctx context.Context, learnerID uuid.UUID, limit, offset int32) ([]OwnTask, int64, error) {
	rows, err := r.q.ListOpenPracticeTasksOfLearner(ctx, sqlcgen.ListOpenPracticeTasksOfLearnerParams{
		CoacheeUserID: learnerID, LimitCount: limit, OffsetCount: offset,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("list open practice tasks: %w", err)
	}
	total, err := r.q.CountOpenPracticeTasksOfLearner(ctx, learnerID)
	if err != nil {
		return nil, 0, fmt.Errorf("count open practice tasks: %w", err)
	}
	tasks := make([]OwnTask, len(rows))
	for i, row := range rows {
		tasks[i] = OwnTask{
			Task:      Task{ID: row.ID.String(), ThreadID: row.ThreadID.String(), Text: row.Text},
			CoachName: row.CoachName,
		}
	}
	return tasks, total, nil
}

// Add gives the learner a task. Repeating a requestID returns the task it added.
// A coach usually adds a few in a row, so only the first one is news.
func (r *Repository) Add(ctx context.Context, userID, threadID, requestID uuid.UUID, text string) (task Task, isNew bool, err error) {
	err = r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		t, isCoach, err := lockThread(ctx, q, userID, threadID, errThreadNotFound)
		if err != nil {
			return err
		}
		if !isCoach {
			return errOnlyCoach
		}
		earlier, err := q.GetPracticeTaskByRequest(ctx, sqlcgen.GetPracticeTaskByRequestParams{ThreadID: threadID, RequestID: requestID})
		if err == nil {
			task = toTask(earlier)
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("get practice task by request: %w", err)
		}
		if t.AccountDeleted {
			return errAccountDeleted
		}
		before, err := q.CountPracticeTasks(ctx, threadID)
		if err != nil {
			return fmt.Errorf("count practice tasks: %w", err)
		}
		if before.Open >= maxOpen {
			return errTooMany
		}
		row, err := q.InsertPracticeTask(ctx, sqlcgen.InsertPracticeTaskParams{ThreadID: threadID, Text: text, RequestID: requestID})
		if err != nil {
			return fmt.Errorf("insert practice task: %w", err)
		}
		task, isNew = toTask(row), true
		if before.JustAdded > 0 {
			return nil
		}
		return r.notifier.PracticeAdded(ctx, tx, t, text)
	})
	return task, isNew, err
}

// Remove takes a task back. Removing one that is gone does nothing.
func (r *Repository) Remove(ctx context.Context, userID, taskID uuid.UUID) error {
	return r.inTx(ctx, func(_ pgx.Tx, q *sqlcgen.Queries) error {
		_, isCoach, err := lockTask(ctx, q, userID, taskID)
		if errors.Is(err, errTaskNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if !isCoach {
			return errOnlyCoach
		}
		if err := q.DeletePracticeTask(ctx, taskID); err != nil {
			return fmt.Errorf("delete practice task: %w", err)
		}
		return nil
	})
}

// SetDone ticks a task off or takes that back. The coach is told once
// everything is done, and not again for tasks they have heard about.
func (r *Repository) SetDone(ctx context.Context, userID, taskID uuid.UUID, done bool) (task Task, err error) {
	err = r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		t, isCoach, err := lockTask(ctx, q, userID, taskID)
		if err != nil {
			return err
		}
		if isCoach {
			return errOnlyLearner
		}
		row, err := q.SetPracticeTaskDone(ctx, sqlcgen.SetPracticeTaskDoneParams{ID: taskID, Done: done})
		if errors.Is(err, pgx.ErrNoRows) { // removed before the lock was free
			return errTaskNotFound
		}
		if err != nil {
			return fmt.Errorf("set practice task done: %w", err)
		}
		task = toTask(row)
		counts, err := q.CountPracticeTasks(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("count practice tasks: %w", err)
		}
		if !done || counts.Open > 0 {
			return nil
		}
		news, err := q.MarkDonePracticeTold(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("mark practice told: %w", err)
		}
		if news == 0 {
			return nil
		}
		return r.notifier.PracticeDone(ctx, tx, t, news)
	})
	return task, err
}

// EraseUser removes the tasks a user gave or was given. Part of deleting an account.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if err := r.q.WithTx(tx).DeletePracticeTasksOfUser(ctx, userID); err != nil {
		return fmt.Errorf("delete practice tasks: %w", err)
	}
	return nil
}

// thread returns a conversation of the user, or notFound if it isn't theirs.
func thread(ctx context.Context, q *sqlcgen.Queries, userID, id uuid.UUID, notFound error) (t sqlcgen.GetPracticeThreadRow, isCoach bool, err error) {
	t, err = q.GetPracticeThread(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, false, notFound
	}
	if err != nil {
		return t, false, fmt.Errorf("get thread: %w", err)
	}
	if userID != t.CoachUserID && userID != t.CoacheeUserID {
		return t, false, notFound
	}
	return t, userID == t.CoachUserID, nil
}

func lockThread(ctx context.Context, q *sqlcgen.Queries, userID, id uuid.UUID, notFound error) (sqlcgen.GetPracticeThreadRow, bool, error) {
	if err := q.LockPracticeThread(ctx, id); err != nil {
		return sqlcgen.GetPracticeThreadRow{}, false, fmt.Errorf("lock thread: %w", err)
	}
	return thread(ctx, q, userID, id, notFound)
}

func lockTask(ctx context.Context, q *sqlcgen.Queries, userID, taskID uuid.UUID) (sqlcgen.GetPracticeThreadRow, bool, error) {
	task, err := q.GetPracticeTask(ctx, taskID)
	if errors.Is(err, pgx.ErrNoRows) {
		return sqlcgen.GetPracticeThreadRow{}, false, errTaskNotFound
	}
	if err != nil {
		return sqlcgen.GetPracticeThreadRow{}, false, fmt.Errorf("get practice task: %w", err)
	}
	return lockThread(ctx, q, userID, task.ThreadID, errTaskNotFound)
}

func (r *Repository) inTx(ctx context.Context, do func(tx pgx.Tx, q *sqlcgen.Queries) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once committed
	if err := do(tx, r.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func toTask(row sqlcgen.PracticeTask) Task {
	task := Task{ID: row.ID.String(), ThreadID: row.ThreadID.String(), Text: row.Text}
	if row.DoneAt.Valid {
		ms := row.DoneAt.Time.UnixMilli()
		task.DoneAtEpochMs = &ms
	}
	return task
}
