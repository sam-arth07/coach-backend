package interest

import "github.com/go-chi/chi/v5"

// RegisterRoutes implements httpserver.RouteRegistrar. POST /interests is
// authed; the handler also requires the COACHEE role.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Post("/interests", h.createInterest)
	})
}
