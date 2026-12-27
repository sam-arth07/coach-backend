package auth

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
)

// ProfileStarter starts the profile of someone who takes on a role. The packages
// of the profiles implement it.
type ProfileStarter interface {
	StartProfile(ctx context.Context, userID uuid.UUID) error
}

type Handler struct {
	repo     *Repository
	profiles map[string]ProfileStarter
}

func NewHandler(repo *Repository, coaches, coachees ProfileStarter) *Handler {
	return &Handler{repo: repo, profiles: map[string]ProfileStarter{"COACH": coaches, "COACHEE": coachees}}
}

func (h *Handler) RegisterRoutes(mux chi.Router) {
	mux.Group(func(r chi.Router) {
		r.Use(h.repo.Middleware())
		r.Get("/me", h.getMe)
		r.Post("/me/role", h.addRole)
	})
}

type meResponse struct {
	ID          string   `json:"id"`
	PhoneNumber string   `json:"phoneNumber"`
	Roles       []string `json:"roles"`
}

func (h *Handler) getMe(w http.ResponseWriter, r *http.Request) {
	u, ok := UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	writeJSON(w, http.StatusOK, meResponse{ID: u.ID.String(), PhoneNumber: u.PhoneNumber, Roles: u.Roles})
}

type addRoleRequest struct {
	Role string `json:"role"`
}

func (h *Handler) addRole(w http.ResponseWriter, r *http.Request) {
	u, ok := UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	var req addRoleRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	if req.Role != "COACH" && req.Role != "COACHEE" {
		apierror.Write(w, r, apierror.Validation("role must be COACH or COACHEE"))
		return
	}

	// Before the role: the app doesn't add a role again that the account has.
	if err := h.profiles[req.Role].StartProfile(r.Context(), u.ID); err != nil {
		apierror.Write(w, r, err)
		return
	}
	if err := h.repo.AddRole(r.Context(), u.ID, req.Role); err != nil {
		apierror.Write(w, r, err)
		return
	}

	roles := append(append([]string{}, u.Roles...), req.Role)
	writeJSON(w, http.StatusOK, meResponse{ID: u.ID.String(), PhoneNumber: u.PhoneNumber, Roles: dedupe(roles)})
}

func dedupe(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
