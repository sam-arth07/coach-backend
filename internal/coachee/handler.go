package coachee

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/internal/platform/storage"
)

// maxGoalLen bounds a goal, in characters.
const maxGoalLen = 300

// profileRepository is the subset of *Repository the handler depends on.
// Declared here (not as a method on *Repository) so tests can substitute a
// fake in-memory implementation instead of hitting a live DB.
type profileRepository interface {
	GetProfile(ctx context.Context, userID uuid.UUID) (sqlcgen.CoacheeProfile, error)
	UpsertProfile(ctx context.Context, arg sqlcgen.UpsertCoacheeProfileParams) (sqlcgen.CoacheeProfile, error)
}

type Handler struct {
	repo     profileRepository
	authRepo *auth.Repository
	refs     storage.Refs
}

func NewHandler(repo *Repository, authRepo *auth.Repository, refs storage.Refs) *Handler {
	return &Handler{repo: repo, authRepo: authRepo, refs: refs}
}

// CoacheeProfile is the wire DTO — guide §3: "deliberately sparse". No id
// field: identity is implicit via the authenticated session, never a path
// or body param.
type CoacheeProfile struct {
	Name     string  `json:"name"`
	PhotoRef *string `json:"photoRef"`
	Location string  `json:"location"`
	// Goal is what they want to achieve. The coaches they have a conversation with see it too.
	Goal string `json:"goal"`
}

func (h *Handler) getProfile(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	dto, err := h.fetchProfile(r.Context(), u)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

// fetchProfile holds the role-check + zero-value-template logic, split out
// from the http.HandlerFunc so it's testable with a plain auth.User value —
// no need to forge auth's unexported request-context key from outside the
// package.
func (h *Handler) fetchProfile(ctx context.Context, u auth.User) (CoacheeProfile, error) {
	if !auth.HasRole(u, "COACHEE") {
		return CoacheeProfile{}, apierror.Forbidden("coachee role required")
	}

	row, err := h.repo.GetProfile(ctx, u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		// First access: no row saved yet. Return the zero-value template
		// with 200, not a 404 — this is an edit form's initial state, not a
		// missing resource (guide §3).
		return CoacheeProfile{}, nil
	}
	if err != nil {
		return CoacheeProfile{}, err
	}
	return h.toDTO(row), nil
}

type putProfileRequest struct {
	Name     string  `json:"name"`
	PhotoRef *string `json:"photoRef"`
	Location string  `json:"location"`
	// Goal is left as it is when missing, because older apps don't send it.
	Goal *string `json:"goal"`
}

func (h *Handler) putProfile(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	var req putProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}

	dto, err := h.saveProfile(r.Context(), u, req)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (h *Handler) saveProfile(ctx context.Context, u auth.User, req putProfileRequest) (CoacheeProfile, error) {
	if !auth.HasRole(u, "COACHEE") {
		return CoacheeProfile{}, apierror.Forbidden("coachee role required")
	}

	photoKey, err := h.refs.ClaimOptional(u.ID, req.PhotoRef)
	if err != nil {
		return CoacheeProfile{}, err
	}
	if req.Goal != nil {
		goal := strings.TrimSpace(*req.Goal)
		if utf8.RuneCountInString(goal) > maxGoalLen {
			return CoacheeProfile{}, apierror.Validation("the goal is too long")
		}
		req.Goal = &goal
	}
	row, err := h.repo.UpsertProfile(ctx, sqlcgen.UpsertCoacheeProfileParams{
		UserID:   u.ID,
		Name:     req.Name,
		PhotoRef: photoKey,
		Location: req.Location,
		Goal:     req.Goal,
	})
	if err != nil {
		return CoacheeProfile{}, err
	}
	return h.toDTO(row), nil
}

func (h *Handler) toDTO(row sqlcgen.CoacheeProfile) CoacheeProfile {
	return CoacheeProfile{Name: row.Name, PhotoRef: h.refs.OptionalURL(row.PhotoRef), Location: row.Location, Goal: row.Goal}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
