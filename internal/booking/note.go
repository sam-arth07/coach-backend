package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/jackc/pgx/v5"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

var errTooLateForNote = apierror.New(http.StatusConflict, "SESSION_STARTED",
	"the note can only be changed before the session starts, and not if it was cancelled")

// SetNote replaces what the learner wrote for the coach when they booked, and
// tells the coach what it says now. An empty text removes it, which is no news.
func (r *Repository) SetNote(ctx context.Context, b sqlcgen.BookingDetail, note string) (sqlcgen.BookingDetail, error) {
	if b.AccountDeleted {
		return sqlcgen.BookingDetail{}, errAccountDeleted
	}
	err := r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		isChanged, err := q.SetBookingNote(ctx, sqlcgen.SetBookingNoteParams{ID: b.ID, Note: note})
		if errors.Is(err, pgx.ErrNoRows) {
			return errTooLateForNote
		}
		if err != nil {
			return fmt.Errorf("set booking note: %w", err)
		}
		if !isChanged || note == "" {
			return nil
		}
		b.Note = note
		return r.notifier.NoteChanged(ctx, tx, b)
	})
	if err != nil {
		return sqlcgen.BookingDetail{}, err
	}
	return r.Get(ctx, b.ID)
}

// putNote handles PUT /bookings/{id}/note with {"note": "..."}.
func (h *Handler) putNote(w http.ResponseWriter, r *http.Request) {
	b, isCoach, ok := h.participantBooking(w, r)
	if !ok {
		return
	}
	if isCoach {
		apierror.Write(w, r, apierror.Forbidden("only the learner can change their note"))
		return
	}
	var body struct {
		Note *string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Note == nil {
		apierror.Write(w, r, apierror.Validation("note is required"))
		return
	}
	note, err := trimmed("note", *body.Note)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	after, err := h.repo.SetNote(r.Context(), b, note)
	respond(w, r, http.StatusOK, toBooking(after, h.refs), err)
}
