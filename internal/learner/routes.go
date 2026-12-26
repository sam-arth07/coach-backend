package learner

import "github.com/go-chi/chi/v5"

// RegisterRoutes implements httpserver.RouteRegistrar.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Get("/me/learners", h.list)
		r.Get("/me/learners/{threadId}", h.get)
		r.Put("/me/learners/{threadId}/note", h.putNote)
	})
}
