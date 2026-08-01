package interest

import "github.com/go-chi/chi/v5"

// RegisterRoutes implements httpserver.RouteRegistrar. POST /interests is
// authed (any signed-in user, not role-gated to COACHEE — the guide doesn't
// restrict submission by role).
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Post("/interests", h.createInterest)
	})
}
