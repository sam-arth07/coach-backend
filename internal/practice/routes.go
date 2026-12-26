package practice

import "github.com/go-chi/chi/v5"

// RegisterRoutes implements httpserver.RouteRegistrar.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Get("/me/practice-tasks", h.listOpen)
		r.Get("/threads/{id}/practice-tasks", h.list)
		r.Post("/threads/{id}/practice-tasks", h.add)
		r.Delete("/practice-tasks/{id}", h.remove)
		r.Put("/practice-tasks/{id}/done", h.putDone)
	})
}
