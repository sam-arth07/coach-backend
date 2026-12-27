package booking

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

const maxSummaryLen = 2000

var (
	errNoSummaryYet = apierror.New(http.StatusConflict, "SESSION_NOT_STARTED",
		"a summary can only be written once the session has started, and not if it was cancelled")
	errAccountDeleted = apierror.New(http.StatusConflict, "ACCOUNT_DELETED", "this account was deleted")
)

// Notifier tells people's phones about a change that has no chat message, inside
// the transaction that makes it. Implemented by internal/notification.
type Notifier interface {
	// SessionOff takes back the reminders for the time in b, which was cancelled
	// or moved away from.
	SessionOff(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error
	// NoteChanged tells the coach what the learner wants them to know now.
	NoteChanged(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error
	// SummaryWritten tells the learner about a summary.
	SummaryWritten(ctx context.Context, tx pgx.Tx, b sqlcgen.BookingDetail) error
}

// SetSummary saves what the coach wrote for the learner after a session, and
// tells the learner when it is the first time. An empty text removes it.
func (r *Repository) SetSummary(ctx context.Context, b sqlcgen.BookingDetail, summary string) (sqlcgen.BookingDetail, error) {
	if b.AccountDeleted {
		return sqlcgen.BookingDetail{}, errAccountDeleted
	}
	err := r.inTx(ctx, func(tx pgx.Tx, q *sqlcgen.Queries) error {
		isFirst, err := q.SetBookingSummary(ctx, sqlcgen.SetBookingSummaryParams{ID: b.ID, Summary: summary})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNoSummaryYet
		}
		if err != nil {
			return fmt.Errorf("set booking summary: %w", err)
		}
		if !isFirst || summary == "" {
			return nil
		}
		b.Summary = summary
		return r.notifier.SummaryWritten(ctx, tx, b)
	})
	if err != nil {
		return sqlcgen.BookingDetail{}, err
	}
	return r.Get(ctx, b.ID)
}

// EarlierSummaries returns a page of the summaries of the pair's sessions before
// this one, and how many there are.
func (r *Repository) EarlierSummaries(ctx context.Context, id uuid.UUID, limit, offset int32) ([]Summary, int64, error) {
	rows, err := r.q.ListEarlierSummaries(ctx, sqlcgen.ListEarlierSummariesParams{BookingID: id, LimitCount: limit, OffsetCount: offset})
	if err != nil {
		return nil, 0, fmt.Errorf("list earlier summaries: %w", err)
	}
	out := make([]Summary, len(rows))
	for i, row := range rows {
		out[i] = Summary{BookingID: row.ID.String(), StartsAtEpochMs: row.StartsAt.Time.UnixMilli(), Summary: row.Summary}
	}
	total, err := r.q.CountEarlierSummaries(ctx, id)
	if err != nil {
		return nil, 0, fmt.Errorf("count earlier summaries: %w", err)
	}
	return out, total, nil
}

// putSummary handles PUT /bookings/{id}/summary with {"summary": "..."}.
func (h *Handler) putSummary(w http.ResponseWriter, r *http.Request) {
	b, isCoach, ok := h.participantBooking(w, r)
	if !ok {
		return
	}
	if !isCoach {
		apierror.Write(w, r, apierror.Forbidden("only the coach can write the summary of a session"))
		return
	}
	var body struct {
		Summary *string `json:"summary"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Summary == nil {
		apierror.Write(w, r, apierror.Validation("summary is required"))
		return
	}
	summary := strings.TrimSpace(*body.Summary)
	if utf8.RuneCountInString(summary) > maxSummaryLen {
		apierror.Write(w, r, apierror.Validation(fmt.Sprintf("summary can have up to %d characters", maxSummaryLen)))
		return
	}
	after, err := h.repo.SetSummary(r.Context(), b, summary)
	respond(w, r, http.StatusOK, toBooking(after, h.refs), err)
}

// getEarlierSummaries handles GET /bookings/{id}/earlier-summaries: what the
// coach wrote after the pair's sessions before this one, latest first.
func (h *Handler) getEarlierSummaries(w http.ResponseWriter, r *http.Request) {
	b, _, ok := h.participantBooking(w, r)
	if !ok {
		return
	}
	limit, offset := pagination(r)
	summaries, total, err := h.repo.EarlierSummaries(r.Context(), b.ID, limit, offset)
	respond(w, r, http.StatusOK, map[string]any{"items": summaries, "total": total}, err)
}
