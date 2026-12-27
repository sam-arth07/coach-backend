package learner

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// Listed is one learner in the coach's list of all of them.
type Listed struct {
	Learner
	ThreadID       string  `json:"threadId"`
	Name           string  `json:"name"`
	PhotoRef       *string `json:"photoRef"`
	AccountDeleted bool    `json:"accountDeleted"`
	// UnpaidSessions took place and weren't noted as paid.
	UnpaidSessions int64 `json:"unpaidSessions"`
	// NextSessionAtEpochMs is null if nothing is booked. It may be going on.
	NextSessionAtEpochMs *int64 `json:"nextSessionAtEpochMs"`
}

type page struct {
	Items []Listed `json:"items"`
	Total int64    `json:"total"`
}

// list handles GET /me/learners?q=&limit=&offset=. q is a part of the name.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	limit, offset := pagination(r)
	result, err := h.repo.List(r.Context(), u.ID, strings.TrimSpace(r.URL.Query().Get("q")), limit, offset)
	for i := range result.Items {
		result.Items[i].PhotoRef = h.refs.OptionalURL(result.Items[i].PhotoRef)
	}
	respond(w, r, result, err)
}

func pagination(r *http.Request) (limit, offset int32) {
	limit = 20
	if n, err := strconv.ParseInt(r.URL.Query().Get("limit"), 10, 32); err == nil && n > 0 {
		limit = int32(min(n, 100))
	}
	if n, err := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 32); err == nil && n > 0 {
		offset = int32(n)
	}
	return limit, offset
}

// List returns the coach's learners whose name contains namePart.
func (r *Repository) List(ctx context.Context, coachID uuid.UUID, namePart string, limit, offset int32) (page, error) {
	rows, err := r.q.ListLearners(ctx, sqlcgen.ListLearnersParams{
		CoachUserID: coachID, NamePart: namePart, LimitCount: limit, OffsetCount: offset,
	})
	if err != nil {
		return page{}, fmt.Errorf("list learners: %w", err)
	}
	total, err := r.q.CountLearners(ctx, sqlcgen.CountLearnersParams{CoachUserID: coachID, NamePart: namePart})
	if err != nil {
		return page{}, fmt.Errorf("count learners: %w", err)
	}
	items := make([]Listed, len(rows))
	for i, row := range rows {
		items[i] = Listed{
			Learner: Learner{
				SessionsDone: row.SessionsDone, LastSessionAtEpochMs: epochMs(row.LastSessionAt), Note: row.Note, Goal: row.Goal,
				TasksToDo: row.TasksToDo, TasksDone: row.TasksDone, PrepaidSessions: row.PrepaidSessions,
			},
			ThreadID:             row.ThreadID.String(),
			Name:                 row.Name,
			PhotoRef:             row.PhotoRef,
			AccountDeleted:       row.AccountDeleted,
			UnpaidSessions:       row.UnpaidSessions,
			NextSessionAtEpochMs: epochMs(row.NextSessionAt),
		}
	}
	return page{Items: items, Total: total}, nil
}

func epochMs(t pgtype.Timestamptz) *int64 {
	if !t.Valid {
		return nil
	}
	ms := t.Time.UnixMilli()
	return &ms
}
