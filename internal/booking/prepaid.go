package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

const maxPrepaid = 100

var (
	errPrepaidChanged = apierror.New(http.StatusConflict, "PREPAID_CHANGED", "a session was booked or cancelled meanwhile, look at the number again")

	// errPrepaidSame rolls back a request that was repeated.
	errPrepaidSame = errors.New("the number of prepaid sessions is the same already")
)

// PrepaidWith is how many sessions a learner has paid a coach for and not booked yet.
type PrepaidWith struct {
	CoachID   string `json:"coachId"`
	CoachName string `json:"coachName"`
	Sessions  int32  `json:"sessions"`
}

// prepaid counts the prepaid sessions that one request to book uses up. Every
// change to their number happens after locking the conversation.
type prepaid struct{ used, left int32 }

func (p *prepaid) take(ctx context.Context, q *sqlcgen.Queries, req request) (bool, error) {
	left, err := q.TakePrepaidSession(ctx, sqlcgen.TakePrepaidSessionParams{CoachUserID: req.coachID, CoacheeUserID: req.coacheeID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("take prepaid session: %w", err)
	}
	p.used, p.left = p.used+1, left
	return true, nil
}

// text says in the confirmation of the booked sessions how many were prepaid.
func (p *prepaid) text(booked int) string {
	switch {
	case p.used == 0:
		return ""
	case int(p.used) == booked:
		return fmt.Sprintf("\nPrepaid, %d left", p.left)
	default:
		return fmt.Sprintf("\n%d of them prepaid, none left", p.used)
	}
}

// ListPrepaid returns the coaches with whom a learner has prepaid sessions left.
func (r *Repository) ListPrepaid(ctx context.Context, coacheeID uuid.UUID) ([]PrepaidWith, error) {
	rows, err := r.q.ListPrepaidSessions(ctx, coacheeID)
	if err != nil {
		return nil, fmt.Errorf("list prepaid sessions: %w", err)
	}
	out := make([]PrepaidWith, len(rows))
	for i, row := range rows {
		out[i] = PrepaidWith{CoachID: row.CoachUserID.String(), CoachName: row.CoachName, Sessions: row.Sessions}
	}
	return out, nil
}

// SetPrepaid notes how many sessions a learner has left, and tells them in the
// chat. was is the number the coach saw, so that a session booked meanwhile isn't
// overlooked. Repeating it does nothing.
func (r *Repository) SetPrepaid(ctx context.Context, coachID, threadID uuid.UUID, sessions, was int32) error {
	key := sqlcgen.GetPrepaidSessionsParams{ThreadID: threadID, CoachUserID: coachID}
	now, err := r.q.GetPrepaidSessions(ctx, key)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return apierror.NotFound("learner not found")
	case err != nil:
		return fmt.Errorf("get prepaid sessions: %w", err)
	case now.AccountDeleted:
		return errAccountDeleted
	case now.Sessions == sessions:
		return nil
	}
	err = r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		if err := r.inbox.SendCoachMessage(ctx, tx, coachID, now.CoacheeUserID, prepaidMessage(sessions)); err != nil {
			return fmt.Errorf("tell the learner: %w", err)
		}
		now, err := q.GetPrepaidSessions(ctx, key)
		switch {
		case err != nil:
			return fmt.Errorf("get prepaid sessions: %w", err)
		case now.Sessions == sessions:
			return errPrepaidSame
		case now.Sessions != was:
			return errPrepaidChanged
		}
		if err := q.SetPrepaidSessions(ctx, sqlcgen.SetPrepaidSessionsParams{
			CoachUserID: coachID, CoacheeUserID: now.CoacheeUserID, Sessions: sessions,
		}); err != nil {
			return fmt.Errorf("set prepaid sessions: %w", err)
		}
		return nil
	})
	if errors.Is(err, errPrepaidSame) {
		return nil
	}
	return err
}

func prepaidMessage(sessions int32) string {
	switch sessions {
	case 0:
		return "You have no prepaid sessions left with me."
	case 1:
		return "You have 1 prepaid session with me now."
	default:
		return fmt.Sprintf("You have %d prepaid sessions with me now.", sessions)
	}
}

func (h *Handler) getPrepaid(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACHEE")
	if !ok {
		return
	}
	list, err := h.repo.ListPrepaid(r.Context(), u.ID)
	respond(w, r, http.StatusOK, list, err)
}

// putPrepaid handles PUT /me/learners/{threadId}/prepaid-sessions with
// {"sessions": 10, "was": 0}.
func (h *Handler) putPrepaid(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACH")
	if !ok {
		return
	}
	threadID, err := uuid.Parse(chi.URLParam(r, "threadId"))
	if err != nil {
		apierror.Write(w, r, apierror.NotFound("learner not found"))
		return
	}
	var body struct {
		Sessions *int32 `json:"sessions"`
		Was      int32  `json:"was"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Sessions == nil || *body.Sessions < 0 || *body.Sessions > maxPrepaid {
		apierror.Write(w, r, apierror.Validation(fmt.Sprintf("sessions must be between 0 and %d", maxPrepaid)))
		return
	}
	err = h.repo.SetPrepaid(r.Context(), u.ID, threadID, *body.Sessions, body.Was)
	respond(w, r, http.StatusOK, map[string]any{"sessions": *body.Sessions}, err)
}
