// Package notification decides what Coach notifies people about and what it
// says. Sending is the push package's job.
package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/auth"
	"coach-backend/internal/messaging"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/push"
)

type Notifier struct {
	push *push.Service
}

func NewNotifier(p *push.Service) *Notifier { return &Notifier{push: p} }

// MessageAdded implements messaging.Notifier. Interests, bookings and
// cancellations all arrive as a message, so this covers them too.
//
// The app opens the conversation from the data: "threadId", and "role", the
// side the recipient is on in it, since one person can be both.
func (n *Notifier) MessageAdded(ctx context.Context, tx pgx.Tx, t messaging.ThreadWithNames, senderIsCoach bool) error {
	recipient, role, sender := t.CoachUserID, "COACH", t.CoacheeName
	if senderIsCoach {
		recipient, role, sender = t.CoacheeUserID, "COACHEE", t.CoachName
	}
	if sender == "" {
		sender = "New message"
	}
	return n.push.Enqueue(ctx, tx, recipient.String(), push.Message{
		Title:       sender,
		Body:        t.LastMessagePreview,
		CollapseKey: "thread-" + t.ID.String(),
		Data:        map[string]string{"type": "message", "threadId": t.ID.String(), "role": role},
	})
}

// reminderID is the id of the reminder that the app also schedules on the phone,
// for when this server sleeps (SessionReminders.kt). It has the time in it, so
// that taking back the one of an earlier time leaves the new one.
func reminderID(b sqlcgen.BookingDetail) string {
	return fmt.Sprintf("session-%s-%d", b.ID, b.StartsAt.Time.UnixMilli())
}

// SessionOff implements booking.Notifier. Someone who is deleting their account
// has no devices left that it could reach; the app clears the reminders there
// when the account's session ends.
func (n *Notifier) SessionOff(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error {
	for _, userID := range []uuid.UUID{b.CoachUserID, b.CoacheeUserID} {
		m := push.Message{Unschedule: reminderID(b), TTL: time.Until(b.StartsAt.Time)}
		if err := n.push.Enqueue(ctx, tx, userID.String(), m); err != nil {
			return err
		}
	}
	return nil
}

// SessionSoon implements booking.ReminderSender. The app opens the session from
// "bookingId", as "role", like a message.
func (n *Notifier) SessionSoon(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error {
	left := time.Until(b.StartsAt.Time)
	remind := func(userID uuid.UUID, role, other, unnamed string) error {
		if other == "" {
			other = unnamed
		}
		return n.push.Enqueue(ctx, tx, userID.String(), push.Message{
			Title:       "Session with " + other,
			Body:        startsIn(left),
			CollapseKey: reminderID(b),
			Unschedule:  reminderID(b),
			Data:        map[string]string{"type": "session", "bookingId": b.ID.String(), "role": role},
			TTL:         left,
		})
	}
	if err := remind(b.CoachUserID, "COACH", b.CoacheeName, "your coachee"); err != nil {
		return err
	}
	return remind(b.CoacheeUserID, "COACHEE", b.CoachName, "your coach")
}

// SessionEnded implements booking.ReminderSender. The page of a past session,
// which this opens, has the button to rate the coach.
func (n *Notifier) SessionEnded(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error {
	coach := b.CoachName
	if coach == "" {
		coach = "your coach"
	}
	return n.push.Enqueue(ctx, tx, b.CoacheeUserID.String(), push.Message{
		Title:       "How was your session with " + coach + "?",
		Body:        "Rate it to help other learners choose",
		CollapseKey: "review-" + b.CoachUserID.String(),
		Data:        map[string]string{"type": "session", "bookingId": b.ID.String(), "role": "COACHEE"},
	})
}

// TimeFree implements booking.AlertSender. The app opens the page of the coach
// in "coachId", which has the free times.
func (n *Notifier) TimeFree(ctx context.Context, tx pgx.Tx, learnerID, coachID uuid.UUID, coachName string) error {
	if coachName == "" {
		coachName = "Your coach"
	}
	return n.push.Enqueue(ctx, tx, learnerID.String(), push.Message{
		Title:       coachName + " has a free time",
		Body:        "Book it before someone else does",
		CollapseKey: "free-time-" + coachID.String(),
		Data:        map[string]string{"type": "freeTime", "coachId": coachID.String(), "role": "COACHEE"},
	})
}

// NoteChanged implements booking.Notifier. The app opens the session, where the
// note is. A later version replaces it.
func (n *Notifier) NoteChanged(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error {
	learner := b.CoacheeName
	if learner == "" {
		learner = "Your coachee"
	}
	return n.push.Enqueue(ctx, tx, b.CoachUserID.String(), push.Message{
		Title:       learner + " wrote a note for your session",
		Body:        b.Note,
		CollapseKey: "note-" + b.ID.String(),
		Data:        map[string]string{"type": "session", "bookingId": b.ID.String(), "role": "COACH"},
		TTL:         time.Until(b.StartsAt.Time),
	})
}

// SummaryWritten implements booking.Notifier. The app opens the session, where
// the summary is.
func (n *Notifier) SummaryWritten(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error {
	coach := b.CoachName
	if coach == "" {
		coach = "Your coach"
	}
	return n.push.Enqueue(ctx, tx, b.CoacheeUserID.String(), push.Message{
		Title:       coach + " wrote about your session",
		Body:        b.Summary,
		CollapseKey: "summary-" + b.ID.String(),
		Data:        map[string]string{"type": "session", "bookingId": b.ID.String(), "role": "COACHEE"},
	})
}

// ReviewReceived implements review.Notifier. The app opens the coach's reviews.
func (n *Notifier) ReviewReceived(ctx context.Context, tx pgx.Tx, r sqlcgen.UpsertReviewRow) error {
	body := r.Comment
	if body == "" {
		body = "Read and answer it"
	}
	return n.push.Enqueue(ctx, tx, r.CoachUserID.String(), push.Message{
		Title:       fmt.Sprintf("%s rated you %d out of 5", r.CoacheeName, r.Rating),
		Body:        body,
		CollapseKey: "review-" + r.ID.String(),
		Data:        map[string]string{"type": "review", "role": "COACH"},
	})
}

// ReviewAnswered implements review.Notifier. The app opens the page of the
// coach in "coachId", where the answer is.
func (n *Notifier) ReviewAnswered(ctx context.Context, tx pgx.Tx, learnerID, coachID uuid.UUID, coachName, reply string) error {
	if coachName == "" {
		coachName = "Your coach"
	}
	return n.push.Enqueue(ctx, tx, learnerID.String(), push.Message{
		Title:       coachName + " answered your review",
		Body:        reply,
		CollapseKey: "review-answer-" + coachID.String(),
		Data:        map[string]string{"type": "reviewAnswer", "coachId": coachID.String(), "role": "COACHEE"},
	})
}

// PracticeAdded implements practice.Notifier. The app opens the tasks of the
// conversation in "threadId".
func (n *Notifier) PracticeAdded(ctx context.Context, tx pgx.Tx, t sqlcgen.GetPracticeThreadRow, text string) error {
	coach := t.CoachName
	if coach == "" {
		coach = "Your coach"
	}
	return n.push.Enqueue(ctx, tx, t.CoacheeUserID.String(), push.Message{
		Title:       coach + " gave you something to practise",
		Body:        text,
		CollapseKey: "practice-" + t.ID.String(),
		Data:        map[string]string{"type": "practice", "threadId": t.ID.String(), "role": "COACHEE"},
	})
}

// PracticeDone implements practice.Notifier. It opens the same as PracticeAdded,
// in the coach's view.
func (n *Notifier) PracticeDone(ctx context.Context, tx pgx.Tx, t sqlcgen.GetPracticeThreadRow, tasks int64) error {
	learner := t.CoacheeName
	if learner == "" {
		learner = "Your coachee"
	}
	body := "1 task done"
	if tasks != 1 {
		body = fmt.Sprintf("%d tasks done", tasks)
	}
	return n.push.Enqueue(ctx, tx, t.CoachUserID.String(), push.Message{
		Title:       learner + " finished their practice",
		Body:        body,
		CollapseKey: "practice-" + t.ID.String(),
		Data:        map[string]string{"type": "practice", "threadId": t.ID.String(), "role": "COACH"},
	})
}

// startsIn needs no time zone, which the server doesn't know for a learner. It
// is rounded to 5 minutes, since it may be read a little later.
func startsIn(left time.Duration) string {
	switch minutes := int(left.Round(5*time.Minute) / time.Minute); {
	case minutes >= 60:
		return "Starts in 1 hour"
	case minutes > 0:
		return fmt.Sprintf("Starts in %d minutes", minutes)
	default:
		return "Starts now"
	}
}

// Wake sends what was queued outside an HTTP request.
func (n *Notifier) Wake() { n.push.Wake() }

// EraseUser removes what is stored about a user, for account deletion.
func (n *Notifier) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	return n.push.Forget(ctx, tx, userID.String())
}

type Handler struct {
	push     *push.Service
	authRepo *auth.Repository
}

func NewHandler(p *push.Service, authRepo *auth.Repository) *Handler {
	return &Handler{push: p, authRepo: authRepo}
}

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Put("/me/push-device", h.registerDevice)
	})
}

type registerDeviceRequest struct {
	DeviceID string `json:"deviceId"`
}

// registerDevice handles PUT /me/push-device. There is nothing to undo it: on
// sign-out the app unregisters with Firebase, which works without a session.
func (h *Handler) registerDevice(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	var req registerDeviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	err := h.push.Register(r.Context(), u.ID.String(), req.DeviceID)
	if errors.Is(err, push.ErrInvalidDevice) {
		apierror.Write(w, r, apierror.Validation("deviceId is not valid"))
		return
	}
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
