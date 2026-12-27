// Package push sends notifications to Android and iOS devices through Firebase
// Cloud Messaging. It knows nothing about the app that uses it: see README.md
// for how to add it to another one.
//
// Notifications go through an outbox table. Enqueue writes to it inside the
// caller's transaction, so a notification exists exactly when the change it is
// about does, and survives a crash or an FCM outage. Run sends what is there.
package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultTTL = 24 * time.Hour
	// maxDevicesPerUser keeps one account from turning every notification into
	// thousands. The devices seen longest ago go first.
	maxDevicesPerUser = 10
	// maxDeviceIDLength is far above what Firebase uses.
	maxDeviceIDLength = 512
	// maxBodyLength, in characters, is more than a phone shows, and keeps a long
	// text from making the message too big for Firebase.
	maxBodyLength = 500
)

// ErrInvalidDevice means a device id can't have come from Firebase.
var ErrInvalidDevice = errors.New("push: invalid device id")

// Message is one notification, or takes one back. FCM allows about 4 KB for all of it, so a long
// Body is shortened.
type Message struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Data reaches the app when the notification is opened, for example to
	// decide which screen to show. Keys must not start with "google", "gcm" or
	// "push.", or be "from" or "message_type".
	Data map[string]string `json:"data,omitempty"`
	// CollapseKey groups notifications of which only the newest matters. A new
	// one replaces an earlier one that is unsent or still on screen. At most 64 bytes.
	CollapseKey string `json:"collapseKey,omitempty"`
	// Unschedule takes back a notification that the app was going to show by
	// itself, given its id. Without a Title and a Body nothing is shown.
	Unschedule string `json:"unschedule,omitempty"`
	// Channel is the Android notification channel. The app must have created it.
	// Empty uses the app's default.
	Channel string `json:"channel,omitempty"`
	// TTL is how long the notification is still worth showing. Default one day,
	// and FCM tries for at most four weeks.
	TTL time.Duration `json:"-"`
}

// Sender delivers a message to one device. The error decides what happens
// next: ErrUnregistered, ErrRejected, a *RetryError, or any other error, which
// is retried too.
type Sender interface {
	Send(ctx context.Context, deviceID string, m Message, ttl time.Duration) error
}

// DB is a pgx transaction, connection or pool.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

type Service struct {
	pool   *pgxpool.Pool
	sender Sender
	log    *slog.Logger
	wake   chan struct{}
}

// New returns a service that sends through sender. With a nil sender push is
// off: devices are still registered, but nothing is queued.
func New(pool *pgxpool.Pool, sender Sender, log *slog.Logger) *Service {
	return &Service{pool: pool, sender: sender, log: log, wake: make(chan struct{}, 1)}
}

// Register makes userID the owner of a device. The app calls it at each start
// and sign-in. A device that belonged to someone else changes hands, and that
// person's unsent notifications no longer go to it.
func (s *Service) Register(ctx context.Context, userID, deviceID string) error {
	if deviceID == "" || len(deviceID) > maxDeviceIDLength {
		return ErrInvalidDevice
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO push_devices (id, user_id) VALUES ($1, $2)
			ON CONFLICT (id) DO UPDATE SET user_id = excluded.user_id, registered_at = now()`,
			deviceID, userID); err != nil {
			return fmt.Errorf("push: save device: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM push_devices WHERE id IN (
				SELECT id FROM push_devices WHERE user_id = $1
				ORDER BY registered_at DESC, id OFFSET $2)`,
			userID, maxDevicesPerUser); err != nil {
			return fmt.Errorf("push: drop oldest devices: %w", err)
		}
		return nil
	})
}

// Forget removes the user's devices, and with them everything unsent. For when
// an account is deleted; signing out needs nothing here.
func (s *Service) Forget(ctx context.Context, tx DB, userID string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM push_devices WHERE user_id = $1`, userID); err != nil {
		return fmt.Errorf("push: forget user: %w", err)
	}
	return nil
}

// Enqueue queues m for every device of userID. Pass the transaction that makes
// the change m is about. It is sent once that has committed and Wake was
// called, which Middleware does for HTTP handlers.
func (s *Service) Enqueue(ctx context.Context, tx DB, userID string, m Message) error {
	if s.sender == nil {
		return nil
	}
	if m.TTL <= 0 {
		m.TTL = defaultTTL
	}
	m.Body = shorten(m.Body)
	payload, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("push: encode message: %w", err)
	}
	if m.CollapseKey != "" {
		// Saves sending what would be replaced at once, and keeps a retry of the
		// older one from arriving after this one. SKIP LOCKED here and below, so
		// that the caller never waits for the sender, or deadlocks with it.
		if _, err := tx.Exec(ctx, `
			DELETE FROM push_deliveries WHERE id IN (
				SELECT id FROM push_deliveries WHERE user_id = $1 AND collapse_key = $2
				FOR UPDATE SKIP LOCKED)`,
			userID, m.CollapseKey); err != nil {
			return fmt.Errorf("push: replace earlier message: %w", err)
		}
	}
	added, err := tx.Exec(ctx, `
		INSERT INTO push_deliveries (device_id, user_id, collapse_key, message, expires_at)
		SELECT id, user_id, $2, $3, now() + $4 FROM push_devices WHERE user_id = $1
		FOR KEY SHARE SKIP LOCKED`,
		userID, m.CollapseKey, payload, m.TTL)
	if err != nil {
		return fmt.Errorf("push: queue message: %w", err)
	}
	if queued, ok := ctx.Value(queuedKey{}).(*atomic.Bool); ok && added.RowsAffected() > 0 {
		queued.Store(true)
	}
	return nil
}

// Wake makes Run look for new messages now. Call it after committing, where
// Middleware doesn't. It never blocks.
func (s *Service) Wake() {
	select {
	case s.wake <- struct{}{}:
	default: // a look is already due
	}
}

type queuedKey struct{}

// Middleware calls Wake after each request that queued something. By then the
// handler has committed.
func (s *Service) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var queued atomic.Bool
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), queuedKey{}, &queued)))
		if queued.Load() {
			s.Wake()
		}
	})
}

func shorten(text string) string {
	if utf8.RuneCountInString(text) <= maxBodyLength {
		return text
	}
	return string([]rune(text)[:maxBodyLength-1]) + "…"
}
