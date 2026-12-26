package review

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// Review is the guide §3 DTO, camelCase over the wire.
type Review struct {
	ID          string `json:"id"`
	CoachID     string `json:"coachId"`
	CoacheeName string `json:"coacheeName"`
	Rating      int    `json:"rating"`
	Comment     string `json:"comment"`
	// Reply is what the coach answered, null if nothing.
	Reply            *string `json:"reply"`
	CreatedAtEpochMs int64   `json:"createdAtEpochMs"`
}

func toDTO(row sqlcgen.ListReviewsByCoachRow) Review {
	return Review{
		ID:               row.ID.String(),
		CoachID:          row.CoachUserID.String(),
		CoacheeName:      row.CoacheeName,
		Rating:           int(row.Rating),
		Comment:          row.Comment,
		Reply:            row.Reply,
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
	HasContacted(ctx context.Context, coachUserID, coacheeUserID uuid.UUID) (bool, error)
	SaveReview(ctx context.Context, arg sqlcgen.UpsertReviewParams) (sqlcgen.UpsertReviewRow, error)
	GetReviewBy(ctx context.Context, coachUserID, coacheeUserID uuid.UUID) (*sqlcgen.GetReviewByCoacheeRow, error)
	ListReviews(ctx context.Context, coachUserID uuid.UUID, limit, offset int32) ([]sqlcgen.ListReviewsByCoachRow, error)
	CountReviews(ctx context.Context, coachUserID uuid.UUID) (int64, error)
	SetReply(ctx context.Context, arg sqlcgen.SetReviewReplyParams) error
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

// createReviewRequest leaves out the coacheeName the client also sends: the
// displayed name comes from the caller's own profile, not from the request.
type createReviewRequest struct {
	Rating  int    `json:"rating"`
	Comment string `json:"comment"`
}

// createReview handles POST /coaches/{coachId}/reviews. A coachee has at most
// one review per coach: 201 for a new one, 200 when this edits the old one.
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

	contacted, err := h.repo.HasContacted(r.Context(), coachID, u.ID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	if !contacted {
		apierror.Write(w, r, apierror.Forbidden("you can review a coach once you've contacted them"))
		return
	}

	row, err := h.repo.SaveReview(r.Context(), sqlcgen.UpsertReviewParams{
		CoachUserID:   coachID,
		CoacheeUserID: pgtype.UUID{Bytes: u.ID, Valid: true},
		Rating:        int32(req.Rating),
		Comment:       req.Comment,
	})
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	status := http.StatusOK
	if row.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, toDTO(sqlcgen.ListReviewsByCoachRow{
		ID: row.ID, CoachUserID: row.CoachUserID, CoacheeName: row.CoacheeName,
		Rating: row.Rating, Comment: row.Comment, Reply: row.Reply, CreatedAt: row.CreatedAt,
	}))
}

type myReviewResponse struct {
	Review *Review `json:"review"`
}

// getMyReview handles GET /coaches/{coachId}/reviews/mine: the review that
// posting again would edit, or null when the caller hasn't left one.
func (h *Handler) getMyReview(w http.ResponseWriter, r *http.Request) {
	coachID, ok := parseCoachID(r)
	if !ok {
		apierror.Write(w, r, apierror.NotFound("coach not found"))
		return
	}
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	row, err := h.repo.GetReviewBy(r.Context(), coachID, u.ID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	var out myReviewResponse
	if row != nil {
		review := toDTO(sqlcgen.ListReviewsByCoachRow(*row))
		out.Review = &review
	}
	writeJSON(w, http.StatusOK, out)
}

// maxReplyLen is in characters.
const maxReplyLen = 1000

// putReply handles PUT /me/reviews/{reviewId}/reply . Only the coach the
// review is about can answer it. The rating and comment are those the coach read:
// the learner may have changed them meanwhile, and the answer isn't to that. An
// empty reply takes the answer back.
func (h *Handler) putReply(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	id, err := uuid.Parse(chi.URLParam(r, "reviewId"))
	if err != nil {
		apierror.Write(w, r, apierror.NotFound("review not found"))
		return
	}
	var req struct {
		Reply   *string `json:"reply"`
		Rating  *int32  `json:"rating"`
		Comment *string `json:"comment"`
	}
	err = json.NewDecoder(r.Body).Decode(&req)
	if err != nil || req.Reply == nil || req.Rating == nil || req.Comment == nil {
		apierror.Write(w, r, apierror.Validation("reply, rating and comment are required"))
		return
	}
	reply := strings.TrimSpace(*req.Reply)
	if utf8.RuneCountInString(reply) > maxReplyLen {
		apierror.Write(w, r, apierror.Validation(fmt.Sprintf("reply can have up to %d characters", maxReplyLen)))
		return
	}
	arg := sqlcgen.SetReviewReplyParams{ID: id, CoachUserID: u.ID, Rating: *req.Rating, Comment: *req.Comment}
	if reply != "" {
		arg.Reply = &reply
	}
	if err := h.repo.SetReply(r.Context(), arg); err != nil {
		apierror.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
