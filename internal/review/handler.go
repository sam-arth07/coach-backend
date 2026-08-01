package review

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// Review is the guide §3 DTO, camelCase over the wire.
type Review struct {
	ID               string `json:"id"`
	CoachID          string `json:"coachId"`
	CoacheeName      string `json:"coacheeName"`
	Rating           int    `json:"rating"`
	Comment          string `json:"comment"`
	CreatedAtEpochMs int64  `json:"createdAtEpochMs"`
}

func toDTO(row sqlcgen.Review) Review {
	return Review{
		ID:               row.ID.String(),
		CoachID:          row.CoachUserID.String(),
		CoacheeName:      row.CoacheeName,
		Rating:           int(row.Rating),
		Comment:          row.Comment,
		CreatedAtEpochMs: row.CreatedAt.Time.UnixMilli(),
	}
}

// reviewStore is the subset of *Repository the handler depends on. Defined
// as an interface (rather than the handler holding *Repository directly) so
// tests can substitute a fake and exercise validation/404 paths without a
// live DB. NewHandler still takes the concrete *Repository, so callers get
// no extra decisions to make.
type reviewStore interface {
	CoachExists(ctx context.Context, coachUserID uuid.UUID) (bool, error)
	CreateReview(ctx context.Context, arg sqlcgen.CreateReviewParams) (sqlcgen.Review, error)
	ListReviews(ctx context.Context, coachUserID uuid.UUID, limit, offset int32) ([]sqlcgen.Review, error)
	CountReviews(ctx context.Context, coachUserID uuid.UUID) (int64, error)
}

type Handler struct {
	repo     reviewStore
	authRepo *auth.Repository
}

func NewHandler(repo *Repository, authRepo *auth.Repository) *Handler {
	return &Handler{repo: repo, authRepo: authRepo}
}

// parseCoachID reads the {coachId} path param. A malformed UUID can't
// reference a real coach_profiles row either, so it's treated the same as
// "not found" rather than surfaced as a separate validation error.
func parseCoachID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "coachId"))
	return id, err == nil
}

func parsePagination(r *http.Request) (limit, offset int32) {
	limit, offset = 20, 0
	q := r.URL.Query()
	if v, err := strconv.ParseInt(q.Get("limit"), 10, 32); err == nil && v > 0 {
		limit = int32(v)
	}
	if limit > 100 {
		limit = 100
	}
	if v, err := strconv.ParseInt(q.Get("offset"), 10, 32); err == nil && v >= 0 {
		offset = int32(v)
	}
	return limit, offset
}

type createReviewRequest struct {
	CoacheeName string `json:"coacheeName"`
	Rating      int    `json:"rating"`
	Comment     string `json:"comment"`
}

func (h *Handler) createReview(w http.ResponseWriter, r *http.Request) {
	coachID, ok := parseCoachID(r)
	if !ok {
		apierror.Write(w, r, apierror.NotFound("coach not found"))
		return
	}

	var req createReviewRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}

	// Validate before the query fires — don't rely on the DB CHECK
	// constraint, the client deserves a useful message.
	if req.Rating < 1 || req.Rating > 5 {
		apierror.Write(w, r, apierror.Validation("rating must be an integer between 1 and 5"))
		return
	}

	exists, err := h.repo.CoachExists(r.Context(), coachID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	if !exists {
		apierror.Write(w, r, apierror.NotFound("coach not found"))
		return
	}

	// Auth in handlers: coachee_user_id comes from the verified session,
	// never from the request body.
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	row, err := h.repo.CreateReview(r.Context(), sqlcgen.CreateReviewParams{
		CoachUserID:   coachID,
		CoacheeUserID: pgtype.UUID{Bytes: u.ID, Valid: true},
		CoacheeName:   req.CoacheeName,
		Rating:        int32(req.Rating),
		Comment:       req.Comment,
	})
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	writeJSON(w, http.StatusCreated, toDTO(row))
}

type listReviewsResponse struct {
	Items []Review `json:"items"`
	Total int64    `json:"total"`
}

func (h *Handler) listReviews(w http.ResponseWriter, r *http.Request) {
	coachID, ok := parseCoachID(r)
	if !ok {
		apierror.Write(w, r, apierror.NotFound("coach not found"))
		return
	}

	exists, err := h.repo.CoachExists(r.Context(), coachID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	if !exists {
		apierror.Write(w, r, apierror.NotFound("coach not found"))
		return
	}

	limit, offset := parsePagination(r)

	rows, err := h.repo.ListReviews(r.Context(), coachID, limit, offset)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	total, err := h.repo.CountReviews(r.Context(), coachID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	items := make([]Review, 0, len(rows))
	for _, row := range rows {
		items = append(items, toDTO(row))
	}

	writeJSON(w, http.StatusOK, listReviewsResponse{Items: items, Total: total})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
