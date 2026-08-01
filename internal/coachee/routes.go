package coachee

import (
	"github.com/go-chi/chi/v5"
)

// RegisterRoutes implements httpserver.RouteRegistrar. Both routes require
// an authenticated session plus the COACHEE role, enforced in the handlers
// themselves (auth.HasRole) — the middleware here only proves "who", not
// "what role".
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Get("/me/coachee-profile", h.getProfile)
		r.Put("/me/coachee-profile", h.putProfile)
	})
}
