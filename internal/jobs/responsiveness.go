// Package jobs holds scheduled batch jobs — work that's deliberately not
// computed inline in a request handler. See guide §9 ("Responsiveness tier
// ... deliberately not a live computation ... recompute as a scheduled job,
// not inline in getCoachById/getRankedCoaches").
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/messaging"
	"coach-backend/internal/platform/db/sqlcgen"
)

// ResponsiveThresholdPercent is the reply-rate cutoff at/above which a coach
// is tagged RESPONSIVE instead of STANDARD. The guide gives the concept
// (Airbnb-Superhost-style periodic recompute) but not an exact number, so
// this is a tunable constant, not a product-mandated figure.
const ResponsiveThresholdPercent = 80

// ResponsivenessJob recomputes responsiveness_stats from raw thread/message
// data. It is invoked from two places only: Scheduler (daily cron) and
// internal/admin's manual-trigger endpoint — never from a request handler
// that's serving a coach-facing read.
type ResponsivenessJob struct {
	pool *pgxpool.Pool
}

func NewResponsivenessJob(pool *pgxpool.Pool) *ResponsivenessJob {
	return &ResponsivenessJob{pool: pool}
}

// Run recomputes and upserts one responsiveness_stats row per coach that has
// at least one thread, inside a single transaction (guide: "Upsert ... inside
// a transaction"). Coaches with zero threads are skipped entirely — no row
// is written for them, so callers fall back to their existing
// default-STANDARD-on-no-row behavior. That's deliberately different from
// writing an explicit 0% row, which would mean "we computed this and it's
// zero" rather than "no data yet".
//
// Returns the number of coaches whose stats were (re)computed this run.
// Callable directly (from a test, or from admin's manual-run endpoint) and
// from the cron callback in Scheduler — the logic lives here, not buried
// inside a cron closure, so it's a single testable/operable unit either way.
//
// This is a background job with no HTTP caller to report errors to for the
// scheduled case, so it logs its own outcome (job name, duration, coaches
// updated, error if any) via log/slog on every call, scheduled or manual.
func (j *ResponsivenessJob) Run(ctx context.Context) (int, error) {
	start := time.Now()

	n, err := j.run(ctx)

	duration := time.Since(start)
	if err != nil {
		slog.ErrorContext(ctx, "job run finished",
			"job", "responsiveness",
			"duration_ms", duration.Milliseconds(),
			"coaches_updated", 0,
			"error", err,
		)
		return 0, err
	}

	slog.InfoContext(ctx, "job run finished",
		"job", "responsiveness",
		"duration_ms", duration.Milliseconds(),
		"coaches_updated", n,
	)
	return n, nil
}

func (j *ResponsivenessJob) run(ctx context.Context) (int, error) {
	tx, err := j.pool.Begin(ctx)
	if err != nil {
		return 0, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once Commit has succeeded

	q := sqlcgen.New(tx)

	rows, err := q.ComputeCoachReplyRates(ctx)
	if err != nil {
		return 0, fmt.Errorf("compute reply rates: %w", err)
	}

	if err := q.DeleteResponsivenessStats(ctx); err != nil {
		return 0, fmt.Errorf("delete old stats: %w", err)
	}
	for _, row := range rows {
		percent, tier := ComputeReplyRateTier(row.TotalThreads, row.RepliedThreads)
		if err := q.UpsertResponsivenessStat(ctx, sqlcgen.UpsertResponsivenessStatParams{
			CoachUserID:      row.CoachUserID,
			ReplyRatePercent: int32(percent), //nolint:gosec // a percentage, 0-100
			ResponsiveTier:   tier,
		}); err != nil {
			return 0, fmt.Errorf("upsert responsiveness stat for coach %s: %w", row.CoachUserID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, fmt.Errorf("commit tx: %w", err)
	}

	return len(rows), nil
}

// ComputeReplyRateTier is the reply-rate/tier formula, split out as a pure
// function so it's directly unit-testable without a database:
//
//	reply_rate_percent = round(100 * repliedThreads / totalThreads)
//	tier = RESPONSIVE if reply_rate_percent >= ResponsiveThresholdPercent, else STANDARD
//
// totalThreads <= 0 returns (0, STANDARD) as a defensive default; in
// practice Run never calls this for a coach with zero threads, since such
// coaches don't appear in ComputeCoachReplyRates's GROUP BY at all.
func ComputeReplyRateTier(totalThreads, repliedThreads int64) (percent int, tier string) {
	percent = messaging.ReplyRatePercent(totalThreads, repliedThreads)
	if percent >= ResponsiveThresholdPercent {
		return percent, "RESPONSIVE"
	}
	return percent, "STANDARD"
}
