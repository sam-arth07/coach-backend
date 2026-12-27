package booking

import "github.com/go-chi/chi/v5"

// RegisterRoutes implements httpserver.RouteRegistrar.
func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Get("/coaches/{id}/slots", h.getSlots)
	r.Get("/coaches/{id}/later-slots", h.getLaterSlots)
	r.Get("/coaches/next-free", h.getNextFree)

	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())

		r.Get("/me/booking-hours", h.getHours)
		r.Put("/me/booking-hours", h.putHours)
		r.Get("/me/session-times", h.getTimes)
		r.Put("/me/session-times/{startsAtEpochMs}", h.putTime)
		r.Put("/me/days-off/{day}", h.putDayOff)
		r.Get("/coaches/{id}/free-time-alert", h.getAlert)
		r.Put("/coaches/{id}/free-time-alert", h.putAlert)
		r.Get("/coaches/{id}/suggested-slots", h.getSuggestedSlots)
		r.Get("/me/bookings", h.list)
		r.Get("/me/prepaid-sessions", h.getPrepaid)
		r.Put("/me/learners/{threadId}/prepaid-sessions", h.putPrepaid)
		r.Get("/me/earnings", h.getEarnings)
		r.Get("/me/progress", h.getProgress)
		r.Post("/bookings", h.create)
		r.Get("/bookings/{id}", h.get)
		r.Post("/bookings/{id}/cancel", h.cancel)
		r.Put("/bookings/{id}/paid", h.putPaid)
		r.Put("/bookings/{id}/note", h.putNote)
		r.Put("/bookings/{id}/summary", h.putSummary)
		r.Get("/bookings/{id}/earlier-summaries", h.getEarlierSummaries)
		r.Get("/bookings/{id}/slots", h.getSlotsToMove)
		r.Post("/bookings/{id}/move", h.move)
	})
}
