package coach

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// maxSaved keeps the list small enough to send whole, so the app can show
// everywhere which coaches are in it.
const maxSaved = 100

var errSavedFull = apierror.New(http.StatusConflict, "SAVED_COACHES_FULL",
	fmt.Sprintf("you can save up to %d coaches", maxSaved))

func (h *Handler) listSavedCoaches(w http.ResponseWriter, r *http.Request) {
	learner, err := learnerFrom(r)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	coaches, err := h.repo.ListSavedCoaches(r.Context(), learner)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, coaches)
}

// saveCoach can be repeated, so the app can retry it after a lost response.
func (h *Handler) saveCoach(w http.ResponseWriter, r *http.Request) {
	learner, err := learnerFrom(r)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	coach, err := h.findCoach(r)
	if errors.Is(err, pgx.ErrNoRows) {
		err = apierror.NotFound("coach not found")
	}
	if err == nil {
		err = h.repo.SaveCoach(r.Context(), learner, uuid.MustParse(coach.ID))
	}
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unsaveCoach also succeeds for a coach who isn't saved, or isn't there any more.
func (h *Handler) unsaveCoach(w http.ResponseWriter, r *http.Request) {
	learner, err := learnerFrom(r)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	if id, err := uuid.Parse(chi.URLParam(r, "id")); err == nil {
		if err := h.repo.UnsaveCoach(r.Context(), learner, id); err != nil {
			apierror.Write(w, r, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func learnerFrom(r *http.Request) (uuid.UUID, error) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		return uuid.Nil, apierror.ErrUnauthorized
	}
	if !auth.HasRole(u, "COACHEE") {
		return uuid.Nil, apierror.Forbidden("only coachees can save coaches")
	}
	return u.ID, nil
}

// ListSavedCoaches returns the coaches the learner saved, the last one first.
func (r *Repository) ListSavedCoaches(ctx context.Context, learner uuid.UUID) ([]Coach, error) {
	rows, err := r.q.ListSavedCoaches(ctx, learner)
	if err != nil {
		return nil, fmt.Errorf("list saved coaches: %w", err)
	}
	cores := make([]coreFields, 0, len(rows))
	for _, row := range rows {
		cores = append(cores, coreFromGetCoachByID(sqlcgen.GetCoachByIDRow(row)))
	}
	return r.assembleCoaches(ctx, cores)
}

// SaveCoach returns errSavedFull when there is no room for another one.
func (r *Repository) SaveCoach(ctx context.Context, learner, coach uuid.UUID) error {
	n, err := r.q.SaveCoach(ctx, sqlcgen.SaveCoachParams{CoacheeUserID: learner, CoachUserID: coach, MaxCount: maxSaved})
	if err != nil {
		return fmt.Errorf("save coach: %w", err)
	}
	if n == 0 {
		return errSavedFull
	}
	return nil
}

func (r *Repository) UnsaveCoach(ctx context.Context, learner, coach uuid.UUID) error {
	if err := r.q.UnsaveCoach(ctx, sqlcgen.UnsaveCoachParams{CoacheeUserID: learner, CoachUserID: coach}); err != nil {
		return fmt.Errorf("unsave coach: %w", err)
	}
	return nil
}
