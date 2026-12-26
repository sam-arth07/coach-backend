package review

import "github.com/go-chi/chi/v5"

// RegisterRoutes implements httpserver.RouteRegistrar. Listing reviews is
// public/marketplace-visible (no auth); submitting one and reading back your own require a session.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Get("/coaches/{coachId}/reviews", h.listReviews)

	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Post("/coaches/{coachId}/reviews", h.createReview)
		r.Get("/coaches/{coachId}/reviews/mine", h.getMyReview)
		r.Put("/me/reviews/{reviewId}/reply", h.putReply)
	})
}
