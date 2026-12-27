package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// AlertSender tells learners that a coach has a free time. Implemented by
// internal/notification.
type AlertSender interface {
	TimeFree(ctx context.Context, tx pgx.Tx, learnerID, coachID uuid.UUID, coachName string) error
	// Wake is called once their transaction has committed.
	Wake()
}

// Alerts tells the learners who asked for it once a coach has a free time. It
// looks at the free times instead of at what changed, because there are many
// ways to get one: a session is cancelled or moved, the coach changes their hours
// or opens a time, or a new day comes within reach.
type Alerts struct {
	repo   *Repository
	sender AlertSender
}

func NewAlerts(repo *Repository, sender AlertSender) *Alerts {
	return &Alerts{repo: repo, sender: sender}
}

// Sweep implements jobs.Sweeper.
func (a *Alerts) Sweep(ctx context.Context) error {
	if err := a.repo.q.DeleteOldFreeTimeAlerts(ctx); err != nil {
		return fmt.Errorf("delete old free time alerts: %w", err)
	}
	if any, err := a.repo.q.HasFreeTimeAlerts(ctx); err != nil || !any {
		return wrap("look for free time alerts", err)
	}
	free, err := a.repo.NextFreeTimes(ctx, nil)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(free))
	for i, f := range free {
		if ids[i], err = uuid.Parse(f.CoachID); err != nil {
			return fmt.Errorf("parse coach id: %w", err)
		}
	}
	told := 0
	err = a.repo.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		alerts, err := q.TakeFreeTimeAlerts(ctx, ids)
		if err != nil {
			return fmt.Errorf("take free time alerts: %w", err)
		}
		for _, alert := range alerts {
			if err := a.sender.TimeFree(ctx, tx, alert.CoacheeUserID, alert.CoachUserID, alert.CoachName); err != nil {
				return err
			}
		}
		told = len(alerts)
		return nil
	})
	if err == nil && told > 0 {
		a.sender.Wake()
	}
	return err
}

func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

func (r *Repository) setAlert(ctx context.Context, learnerID, coachID uuid.UUID, on bool) error {
	if !on {
		return wrap("delete free time alert", r.q.DeleteFreeTimeAlert(ctx, sqlcgen.DeleteFreeTimeAlertParams{CoacheeUserID: learnerID, CoachUserID: coachID}))
	}
	coach, err := r.q.GetBookableCoach(ctx, coachID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("get coach: %w", err)
	}
	// The profile of a deleted account stays, without these.
	if err != nil || coach.DeliveryMode == nil || coach.PricePerSession == nil {
		return apierror.NotFound("coach not found")
	}
	return wrap("add free time alert", r.q.AddFreeTimeAlert(ctx, sqlcgen.AddFreeTimeAlertParams{CoacheeUserID: learnerID, CoachUserID: coachID}))
}

type alert struct {
	On *bool `json:"on"`
}

// getAlert handles GET /coaches/{id}/free-time-alert: whether the learner will
// be told once this coach has a free time.
func (h *Handler) getAlert(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACHEE")
	if !ok {
		return
	}
	id, ok := pathID(w, r, "coach not found")
	if !ok {
		return
	}
	on, err := h.repo.q.HasFreeTimeAlert(r.Context(), sqlcgen.HasFreeTimeAlertParams{CoacheeUserID: u.ID, CoachUserID: id})
	respond(w, r, http.StatusOK, alert{On: &on}, wrap("get free time alert", err))
}

// putAlert handles PUT /coaches/{id}/free-time-alert with {"on": true|false}.
func (h *Handler) putAlert(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACHEE")
	if !ok {
		return
	}
	id, ok := pathID(w, r, "coach not found")
	if !ok {
		return
	}
	var body alert
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.On == nil {
		apierror.Write(w, r, apierror.Validation("on must be true or false"))
		return
	}
	respond(w, r, http.StatusOK, body, h.repo.setAlert(r.Context(), u.ID, id, *body.On))
}
