package jobs

import (
	"context"
	"log/slog"

	"github.com/robfig/cron/v3"
)

// responsivenessCronSpec runs the job daily at 3am server time — a sane
// off-peak default for a ~1000-user app on a single hosting region, not a
// product-mandated schedule. Standard 5-field cron syntax (robfig/cron
// default parser): minute hour day-of-month month day-of-week.
const responsivenessCronSpec = "0 3 * * *"

// deletionsCronSpec is this often because a free hosted server sleeps when
// nobody uses it, so a daily job could miss its moment every day.
const deletionsCronSpec = "@every 5m"

// Sweeper finishes account deletions. Implemented by internal/account.
type Sweeper interface {
	Sweep(ctx context.Context) error
}

// Scheduler runs the background jobs on their cron schedules. It wraps
// robfig/cron so callers (main.go) only deal with Start/Stop lifecycle
// methods, matching the shape of the http.Server they already manage.
type Scheduler struct {
	cron      *cron.Cron
	job       *ResponsivenessJob
	deletions Sweeper
}

func NewScheduler(job *ResponsivenessJob, deletions Sweeper) *Scheduler {
	c := cron.New()
	s := &Scheduler{cron: c, job: job, deletions: deletions}

	if _, err := c.AddFunc(responsivenessCronSpec, s.runScheduled); err != nil {
		// AddFunc only fails on a malformed cron spec, which is a build-time
		// programmer error (the constant above), not a runtime condition —
		// fail loudly rather than silently never scheduling the job.
		panic("jobs: invalid cron spec " + responsivenessCronSpec + ": " + err.Error())
	}
	if _, err := c.AddFunc(deletionsCronSpec, s.sweepDeletions); err != nil {
		panic("jobs: invalid cron spec " + deletionsCronSpec + ": " + err.Error())
	}

	return s
}

func (s *Scheduler) sweepDeletions() {
	if err := s.deletions.Sweep(context.Background()); err != nil {
		slog.Error("account deletions are not finished yet", "error", err)
	}
}

// runScheduled is the cron callback. ResponsivenessJob.Run already logs its
// own structured outcome (this is a background job with no HTTP caller to
// report to), so this wrapper only needs to invoke it — it deliberately
// swallows the returned error rather than propagating it anywhere, since
// there's nowhere for a cron callback to propagate it to.
func (s *Scheduler) runScheduled() {
	_, _ = s.job.Run(context.Background())
}

// Start begins the cron scheduler in its own goroutine. Non-blocking —
// call once after the DB pool is ready.
func (s *Scheduler) Start() {
	slog.Info("responsiveness scheduler starting", "cron_spec", responsivenessCronSpec)
	s.cron.Start()
}

// Stop stops the scheduler and blocks until any in-flight job run finishes.
// Call during graceful shutdown, before closing the DB pool — Run holds a
// transaction against that pool while it executes.
func (s *Scheduler) Stop() {
	ctx := s.cron.Stop()
	<-ctx.Done()
	slog.Info("responsiveness scheduler stopped")
}
