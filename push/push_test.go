package push_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/dbtest"
	"coach-backend/push"
)

// fakeSender records what is sent, and fails the way fail says.
type fakeSender struct {
	mu   sync.Mutex
	sent []string // "device: body"
	fail func(deviceID string) error
}

func (f *fakeSender) Send(_ context.Context, deviceID string, m push.Message, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		if err := f.fail(deviceID); err != nil {
			return err
		}
	}
	f.sent = append(f.sent, deviceID+": "+m.Body)
	return nil
}

func (f *fakeSender) all() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Sorted(slices.Values(f.sent))
}

type fixture struct {
	t      *testing.T
	pool   *pgxpool.Pool
	sender *fakeSender
	*push.Service
}

func setUp(t *testing.T) *fixture {
	t.Parallel()
	f := &fixture{t: t, pool: dbtest.New(t), sender: &fakeSender{}}
	f.Service = push.New(f.pool, f.sender, slog.New(slog.DiscardHandler))
	return f
}

func (f *fixture) register(user, device string) {
	f.t.Helper()
	if err := f.Register(context.Background(), user, device); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) enqueue(user string, m push.Message) {
	f.t.Helper()
	if err := f.Enqueue(context.Background(), f.pool, user, m); err != nil {
		f.t.Fatal(err)
	}
}

// runOnce sends what is due, the way a server that starts and stops does.
func (f *fixture) runOnce() {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f.Run(ctx)
}

func (f *fixture) exec(sql string) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) wantSent(want ...string) {
	f.t.Helper()
	if got := f.sender.all(); !slices.Equal(got, want) {
		f.t.Fatalf("sent %q, want %q", got, want)
	}
}

func (f *fixture) wantRows(table string, want int) {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	if n != want {
		f.t.Fatalf("%s has %d rows, want %d", table, n, want)
	}
}

func TestSendsToEveryDeviceOfTheUserOnce(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	f.register("asha", "tablet")
	f.register("ravi", "other")
	f.enqueue("asha", push.Message{Body: "hi"})
	f.runOnce()
	f.runOnce()
	f.wantSent("phone: hi", "tablet: hi")
	f.wantRows("push_deliveries", 0)
}

func TestNothingIsSentWhenTheTransactionRollsBack(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	failed := errors.New("the change failed")
	err := pgx.BeginFunc(context.Background(), f.pool, func(tx pgx.Tx) error {
		if err := f.Enqueue(context.Background(), tx, "asha", push.Message{Body: "hi"}); err != nil {
			return err
		}
		return failed
	})
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
	f.runOnce()
	f.wantSent()
}

func TestDeviceThatChangedHandsDoesNotGetTheOldOwnersMessages(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	f.enqueue("asha", push.Message{Body: "for asha"})
	f.register("ravi", "phone")
	f.enqueue("ravi", push.Message{Body: "for ravi"})
	f.enqueue("asha", push.Message{Body: "for asha too"})
	f.runOnce()
	f.wantSent("phone: for ravi")
	f.wantRows("push_deliveries", 0)
}

func TestNewerMessageReplacesAnUnsentOneWithTheSameKey(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	f.enqueue("asha", push.Message{Body: "first", CollapseKey: "chat-1"})
	f.enqueue("asha", push.Message{Body: "second", CollapseKey: "chat-1"})
	f.enqueue("asha", push.Message{Body: "elsewhere", CollapseKey: "chat-2"})
	f.runOnce()
	f.wantSent("phone: elsewhere", "phone: second")
}

func TestOneDeviceFailingIsRetriedWithoutSendingToTheOtherAgain(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	f.register("asha", "tablet")
	f.sender.fail = func(device string) error {
		if device == "tablet" {
			return &push.RetryError{After: time.Hour, Err: errors.New("busy")}
		}
		return nil
	}
	f.enqueue("asha", push.Message{Body: "hi", TTL: 12 * time.Hour})
	f.runOnce()
	f.wantSent("phone: hi")

	f.sender.fail = nil
	f.runOnce() // too early: FCM said to wait an hour
	f.wantSent("phone: hi")

	f.exec(`UPDATE push_deliveries SET next_attempt_at = next_attempt_at - interval '59 minutes'`)
	f.runOnce()
	f.wantSent("phone: hi")
	f.exec(`UPDATE push_deliveries SET next_attempt_at = next_attempt_at - interval '1 minute'`)
	f.runOnce()
	f.wantSent("phone: hi", "tablet: hi")
}

func TestExpiredMessageIsDropped(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	f.enqueue("asha", push.Message{Body: "hi", TTL: time.Hour})
	f.exec(`UPDATE push_deliveries SET expires_at = now() - interval '1 second'`)
	f.runOnce()
	f.wantSent()
	f.wantRows("push_deliveries", 0)
}

func TestUninstalledDeviceIsForgottenAndABadMessageIsNotRetried(t *testing.T) {
	f := setUp(t)
	f.register("asha", "uninstalled")
	f.register("asha", "phone")
	f.sender.fail = func(device string) error {
		if device == "uninstalled" {
			return fmt.Errorf("%w: gone", push.ErrUnregistered)
		}
		return fmt.Errorf("%w: too long", push.ErrRejected)
	}
	f.enqueue("asha", push.Message{Body: "hi"})
	f.runOnce()
	f.wantRows("push_deliveries", 0)
	f.wantRows("push_devices", 1)
}

func TestOnlyTheNewestDevicesAreKept(t *testing.T) {
	f := setUp(t)
	for i := range 12 {
		f.register("asha", fmt.Sprintf("device-%02d", i))
	}
	f.enqueue("asha", push.Message{Body: "hi"})
	f.runOnce()
	sent := f.sender.all()
	if len(sent) != 10 || sent[0] != "device-02: hi" {
		t.Fatalf("sent %q, want the 10 newest devices", sent)
	}
	for _, bad := range []string{"", string(make([]byte, 600))} {
		if err := f.Register(context.Background(), "asha", bad); !errors.Is(err, push.ErrInvalidDevice) {
			t.Errorf("Register(%d bytes) = %v, want ErrInvalidDevice", len(bad), err)
		}
	}
}

func TestManyMessagesAreSentAcrossTwoServersOnce(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	const n = 250
	for i := range n {
		f.enqueue("asha", push.Message{Body: fmt.Sprintf("%03d", i)})
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(f.runOnce)
	}
	wg.Wait()
	sent := f.sender.all()
	if len(sent) != n || len(slices.Compact(sent)) != n {
		t.Fatalf("sent %d messages, want %d different ones", len(sent), n)
	}
}

// Requests that end wake the sender, so a message goes out right away and
// nothing has to poll.
func TestMiddlewareSendsAfterTheRequest(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	defer func() { stop(); <-done }()

	handler := f.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if err := f.Enqueue(r.Context(), f.pool, "asha", push.Message{Body: r.URL.Query().Get("body")}); err != nil {
			t.Error(err)
		}
	}))
	for i, body := range []string{"one", "two"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/?body="+body, nil))
		deadline := time.Now().Add(5 * time.Second)
		for len(f.sender.all()) <= i {
			if time.Now().After(deadline) {
				t.Fatalf("%q was not sent", body)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func TestWithoutASenderNothingIsQueued(t *testing.T) {
	f := setUp(t)
	off := push.New(f.pool, nil, slog.New(slog.DiscardHandler))
	f.register("asha", "phone")
	if err := off.Enqueue(context.Background(), f.pool, "asha", push.Message{Body: "hi"}); err != nil {
		t.Fatal(err)
	}
	f.wantRows("push_deliveries", 0)
	off.Run(context.Background()) // returns at once
}

func TestForgettingAUserDropsTheirDevicesAndMessages(t *testing.T) {
	f := setUp(t)
	f.register("asha", "phone")
	f.register("ravi", "other")
	f.enqueue("asha", push.Message{Body: "hi"})
	if err := f.Forget(context.Background(), f.pool, "asha"); err != nil {
		t.Fatal(err)
	}
	f.runOnce()
	f.wantSent()
	f.wantRows("push_devices", 1)
}
