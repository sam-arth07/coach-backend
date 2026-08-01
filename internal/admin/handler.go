// Package admin provides internal, shared-secret-gated admin actions.
// Deliberately not Clerk-gated — see guide §9 ("v1 is manual/admin-set ...
// build an internal admin action") and this package's middleware.go for why
// a full RBAC system would be over-engineering for a single v1 action.
package admin

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/jobs"
	"coach-backend/internal/platform/apierror"
)

type Handler struct {
	repo        *Repository
	job         *jobs.ResponsivenessJob
	adminAPIKey string
}

// NewHandler builds the admin domain from a pool and the configured admin
// API key. It constructs its own jobs.ResponsivenessJob against the same
// pool used elsewhere (e.g. by internal/jobs.Scheduler in main.go) — the job
// itself is stateless aside from the pool, so there's no need to thread a
// shared instance through main.go just for this manual-trigger endpoint.
func NewHandler(pool *pgxpool.Pool, adminAPIKey string) *Handler {
	return &Handler{
		repo:        NewRepository(pool),
		job:         jobs.NewResponsivenessJob(pool),
		adminAPIKey: adminAPIKey,
	}
}

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Route("/admin", func(r chi.Router) {
		r.Use(Middleware(h.adminAPIKey))
		r.Patch("/coaches/{coachId}/verification", h.updateVerification)
		r.Post("/jobs/responsiveness/run", h.runResponsivenessJob)
	})
}

var validVerificationStatuses = map[string]bool{
	"NONE":     true,
	"PENDING":  true,
	"VERIFIED": true,
}

type updateVerificationRequest struct {
	Status string `json:"status"`
}

// updateVerification is the v1 manual verification flip (guide §9): there's
// no self-serve "verify yourself" flow by design, only this internal action.
func (h *Handler) updateVerification(w http.ResponseWriter, r *http.Request) {
	coachID, err := uuid.Parse(chi.URLParam(r, "coachId"))
	if err != nil {
		apierror.Write(w, r, apierror.Validation("coachId must be a valid uuid"))
		return
	}

	var req updateVerificationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	if !validVerificationStatuses[req.Status] {
		apierror.Write(w, r, apierror.Validation("status must be one of NONE, PENDING, VERIFIED"))
		return
	}

	if err := h.repo.UpdateCoachVerificationStatus(r.Context(), coachID, req.Status); err != nil {
		apierror.Write(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

type runResponsivenessJobResponse struct {
	CoachesUpdated int `json:"coachesUpdated"`
}

// runResponsivenessJob exists purely so the batch job (internal/jobs,
// normally cron-scheduled at 3am) can be tested/operated without waiting for
// the schedule — standard ops practice for any cron job.
func (h *Handler) runResponsivenessJob(w http.ResponseWriter, r *http.Request) {
	n, err := h.job.Run(r.Context())
	if err != nil {
		apierror.Write(w, r, apierror.ErrInternal)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(runResponsivenessJobResponse{CoachesUpdated: n})
}
