package messaging

import (
	"github.com/go-chi/chi/v5"
)

// RegisterRoutes implements httpserver.RouteRegistrar. All messaging routes
// require an authenticated caller — gated internally via authRepo.Middleware,
// same pattern as internal/auth/handler.go — so cmd/api doesn't need to know
// which routes are protected.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())

		r.Get("/me/threads", h.listThreads)
		r.Get("/me/threads/stats", h.threadStats)
		r.Post("/threads", h.createThread)
		r.Get("/threads/{id}", h.getThread)
		r.Get("/threads/{id}/messages", h.getMessages)
		r.Get("/threads/{id}/has-reply", h.hasReply)
		r.Post("/threads/{id}/messages", h.sendMessage)
	})
}
