package push

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	batchSize      = 100
	maxConcurrent  = 20
	attemptTimeout = 15 * time.Second
	// lease is how long a claimed delivery is left alone. It must be longer than
	// a batch can take (batchSize / maxConcurrent * attemptTimeout), or two
	// servers could send the same one.
	lease = 2 * time.Minute
	// FCM asks for at least 10 seconds before a retry.
	minBackoff = 10 * time.Second
	maxBackoff = 30 * time.Minute
	// dbRetry is the wait after a database error.
	dbRetry      = 30 * time.Second
	finalTimeout = 10 * time.Second
)

type delivery struct {
	id       int64
	deviceID string
	payload  []byte
	attempts int
	ttl      time.Duration
	wanted   bool
	claimed  time.Time
}

// Run sends queued messages until ctx is done. It starts with whatever an
// earlier process left behind. While there is nothing to send it doesn't touch
// the database, so a serverless one can sleep. Several servers can run it on
// the same database.
func (s *Service) Run(ctx context.Context) {
	if s.sender == nil {
		return
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			// The last requests may have queued something.
			final, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalTimeout)
			defer cancel()
			if _, err := s.sendDue(final); err != nil {
				s.log.Warn("push: stopped with messages left, the next start sends them", "error", err)
			}
			return
		case <-s.wake:
		case <-timer.C:
		}
		// Not ctx: a batch that has started is finished.
		wait, err := s.sendDue(context.WithoutCancel(ctx))
		if err != nil {
			s.log.Error("push: sending queued messages failed", "error", err)
			wait = dbRetry
		}
		timer.Stop()
		if wait >= 0 {
			timer.Reset(wait)
		}
	}
}

// sendDue sends everything that is due and returns how long until something
// else is, negative if nothing is left.
func (s *Service) sendDue(ctx context.Context) (time.Duration, error) {
	for {
		batch, err := s.claim(ctx)
		if err != nil {
			return 0, err
		}
		if len(batch) == 0 {
			break
		}
		if err := s.sendBatch(ctx, batch); err != nil {
			return 0, err
		}
	}
	var next *time.Duration
	err := s.pool.QueryRow(ctx, `SELECT min(next_attempt_at) - now() FROM push_deliveries`).Scan(&next)
	if err != nil {
		return 0, fmt.Errorf("find next attempt: %w", err)
	}
	if next == nil {
		return -1, nil
	}
	return max(*next, 0), nil
}

func (s *Service) claim(ctx context.Context) ([]delivery, error) {
	claimed := time.Now()
	// A device that changed hands since the message was queued isn't sent it.
	rows, err := s.pool.Query(ctx, `
		WITH due AS (
			SELECT id FROM push_deliveries WHERE next_attempt_at <= now()
			ORDER BY next_attempt_at, id LIMIT $1 FOR UPDATE SKIP LOCKED
		)
		UPDATE push_deliveries d
		SET attempts = attempts + 1, next_attempt_at = now() + $2
		FROM due, push_devices v
		WHERE d.id = due.id AND v.id = d.device_id
		RETURNING d.id, d.device_id, d.message, d.attempts, d.expires_at - now(),
		          d.expires_at > now() AND v.user_id = d.user_id`,
		batchSize, lease)
	if err != nil {
		return nil, fmt.Errorf("claim deliveries: %w", err)
	}
	batch, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (delivery, error) {
		d := delivery{claimed: claimed}
		err := row.Scan(&d.id, &d.deviceID, &d.payload, &d.attempts, &d.ttl, &d.wanted)
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("claim deliveries: %w", err)
	}
	return batch, nil
}

func (s *Service) sendBatch(ctx context.Context, batch []delivery) error {
	results := make([]error, len(batch))
	slots := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for i, d := range batch {
		if !d.wanted {
			continue // finished without sending
		}
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			results[i] = s.send(ctx, d)
		})
	}
	wg.Wait()

	var finished []int64
	for i, d := range batch {
		err := results[i]
		var retry *RetryError
		switch {
		case err == nil:
			finished = append(finished, d.id)
		case errors.Is(err, ErrUnregistered):
			// Unless the app registered again in the meantime. Its deliveries go with it.
			if _, err := s.pool.Exec(ctx, `DELETE FROM push_devices WHERE id = $1 AND registered_at < $2`, d.deviceID, d.claimed); err != nil {
				return fmt.Errorf("delete device: %w", err)
			}
			finished = append(finished, d.id)
		case errors.Is(err, ErrRejected):
			s.log.Error("push: message dropped", "delivery", d.id, "error", err)
			finished = append(finished, d.id)
		default:
			wait := backoff(d.attempts)
			if errors.As(err, &retry) {
				wait = max(wait, retry.After)
			}
			s.log.Warn("push: will retry", "delivery", d.id, "attempt", d.attempts, "in", wait, "error", err)
			if _, err := s.pool.Exec(ctx, `UPDATE push_deliveries SET next_attempt_at = now() + $2 WHERE id = $1`, d.id, wait); err != nil {
				return fmt.Errorf("reschedule delivery: %w", err)
			}
		}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM push_deliveries WHERE id = ANY($1)`, finished); err != nil {
		return fmt.Errorf("delete finished deliveries: %w", err)
	}
	return nil
}

func (s *Service) send(ctx context.Context, d delivery) error {
	var m Message
	if err := json.Unmarshal(d.payload, &m); err != nil {
		return fmt.Errorf("%w: %w", ErrRejected, err)
	}
	ctx, cancel := context.WithTimeout(ctx, attemptTimeout)
	defer cancel()
	return s.sender.Send(ctx, d.deviceID, m, d.ttl)
}

// backoff doubles from minBackoff, plus up to half of it at random so that
// messages that failed together aren't all retried together.
func backoff(attempts int) time.Duration {
	wait := maxBackoff
	if shift := attempts - 1; shift < 8 {
		wait = min(minBackoff<<shift, maxBackoff)
	}
	return wait + rand.N(wait/2) //nolint:gosec // spreading load, not a secret
}
