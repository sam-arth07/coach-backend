package coach

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/featureflag"
)

const (
	defaultLimit = 20
	maxLimit     = 100
)

type Handler struct {
	repo     *Repository
	authRepo *auth.Repository
	flags    featureflag.Client
	calendar Calendar
}

// Option configures optional Handler dependencies without changing the
// two-argument constructor shape main.go will wire up.
type Option func(*Handler)

// WithFeatureFlags wires a real featureflag.Client in (main.go passes the
// one built from cfg.ConfigCatSDKKey). Without this option the handler uses
// a no-op client that always returns the caller-supplied default, same as
// featureflag.New("") — see internal/platform/featureflag.
func WithFeatureFlags(flags featureflag.Client) Option {
	return func(h *Handler) { h.flags = flags }
}

// Calendar has when coaches can be booked, soonest first and in the coach's own
// time zone. internal/booking implements it.
type Calendar interface {
	FreeTimes(ctx context.Context, coachID uuid.UUID) ([]time.Time, error)
}

// WithCalendar puts the coach's next free times on their page. Without it the page has none.
func WithCalendar(calendar Calendar) Option {
	return func(h *Handler) { h.calendar = calendar }
}

func NewHandler(repo *Repository, authRepo *auth.Repository, opts ...Option) *Handler {
	h := &Handler{repo: repo, authRepo: authRepo, flags: featureflag.New("")}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Get("/categories", h.getCategories)
	r.Get("/coaches", h.listCoaches)
	r.Get("/coaches/featured", h.listFeaturedCoaches)
	r.Get("/coaches/ranked", h.listRankedCoaches)
	r.Get("/coaches/search", h.searchCoaches)
	r.Get("/coaches/{id}", h.getCoachByID)
	r.Get("/c/{id}", h.getCoachPage)

	r.Group(func(pr chi.Router) {
		pr.Use(h.authRepo.Middleware())
		pr.Get("/me/coach-profile", h.getMyCoachProfile)
		pr.Put("/me/coach-profile", h.updateMyCoachProfile)
		pr.Get("/me/saved-coaches", h.listSavedCoaches)
		pr.Put("/me/saved-coaches/{id}", h.saveCoach)
		pr.Delete("/me/saved-coaches/{id}", h.unsaveCoach)
	})
}

type paginatedCoaches struct {
	Items []Coach `json:"items"`
	Total int     `json:"total"`
}

func (h *Handler) getCategories(w http.ResponseWriter, r *http.Request) {
	categories, err := h.repo.ListCategories(r.Context())
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, categories)
}

func (h *Handler) listCoaches(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r)
	categoryID := parseOptionalString(r, "categoryId")

	coaches, total, err := h.repo.ListCoaches(r.Context(), categoryID, limit, offset)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, paginatedCoaches{Items: coaches, Total: total})
}

func (h *Handler) listFeaturedCoaches(w http.ResponseWriter, r *http.Request) {
	coaches, err := h.repo.ListFeaturedCoaches(r.Context())
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, coaches)
}

// listRankedCoaches is the default/recommended discovery endpoint (guide
// §5.1: "This should be the default discovery endpoint, not
// getAllCoaches/getCoachesByCategory"; guide §9 for the scoring rationale).
// Clients building a general browse/discover screen should call this
// instead of GET /coaches — GET /coaches and GET /coaches/featured exist
// for plain/curated listing, not as the primary discovery surface.
//
// Sorting happens in Go (see scorer.go's Score) over the full eligible set
// for the category, then the result is paginated in memory — see
// Repository.ListCoachesForRanking and db/queries/coach.sql for why this
// isn't pushed down to SQL.
func (h *Handler) listRankedCoaches(w http.ResponseWriter, r *http.Request) {
	limit, offset := parseLimitOffset(r)
	categoryID := parseOptionalString(r, "categoryId")

	// Demonstration hook only: no real boost source exists yet (guide §9 —
	// reserved for a future paid-placement tier), so boostMultiplier stays
	// 0.0 regardless of the flag. This just proves the wiring works for
	// when a real boost signal shows up.
	boostMultiplier := 0.0
	if h.flags.BoolValue(r.Context(), "ranking-boost-enabled", "", false) {
		boostMultiplier = 0.0
	}

	coaches, err := h.repo.ListCoachesForRanking(r.Context(), categoryID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	sort.SliceStable(coaches, func(i, j int) bool {
		return Score(coaches[i], boostMultiplier) > Score(coaches[j], boostMultiplier)
	})

	total := len(coaches)
	page := paginateCoaches(coaches, limit, offset)
	writeJSON(w, http.StatusOK, paginatedCoaches{Items: page, Total: total})
}

func (h *Handler) getCoachByID(w http.ResponseWriter, r *http.Request) {
	coach, err := h.findCoach(r)
	if errors.Is(err, pgx.ErrNoRows) {
		apierror.Write(w, r, apierror.NotFound("coach not found"))
		return
	}
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, coach)
}

func (h *Handler) searchCoaches(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("q")
	if query == "" {
		apierror.Write(w, r, apierror.Validation("q is required"))
		return
	}
	limit, offset := parseLimitOffset(r)

	categories, err := h.repo.ListCategories(r.Context())
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	names := make(map[string]string, len(categories))
	for _, c := range categories {
		names[c.ID] = c.Name
	}
	coaches, err := h.repo.ListCoachesForRanking(r.Context(), nil)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	found := search(coaches, names, query)
	writeJSON(w, http.StatusOK, paginatedCoaches{Items: paginateCoaches(found, limit, offset), Total: len(found)})
}

func (h *Handler) getMyCoachProfile(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	if !auth.HasRole(u, "COACH") {
		apierror.Write(w, r, apierror.Forbidden("only coaches have a coach profile"))
		return
	}

	profile, exists, err := h.repo.GetCoachProfile(r.Context(), u.ID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	if !exists {
		// Template on first access, not a 404 — see guide's edit-oriented
		// framing of CoachProfile vs. the marketplace-facing Coach.
		writeJSON(w, http.StatusOK, zeroCoachProfile())
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (h *Handler) updateMyCoachProfile(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	if !auth.HasRole(u, "COACH") {
		apierror.Write(w, r, apierror.Forbidden("only coaches have a coach profile"))
		return
	}

	var profile coachProfileUpdate
	if err := json.NewDecoder(r.Body).Decode(&profile); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	// verificationStatus is intentionally never read from the request body —
	// no self-serve verify flow (guide §9). Repository.UpsertCoachProfile
	// doesn't even accept it as a parameter.

	if err := validateProfileWrite(profile); err != nil {
		apierror.Write(w, r, err)
		return
	}

	if err := h.repo.UpsertCoachProfile(r.Context(), u.ID, profile); err != nil {
		apierror.Write(w, r, err)
		return
	}

	updated, _, err := h.repo.GetCoachProfile(r.Context(), u.ID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func zeroCoachProfile() CoachProfile {
	return CoachProfile{
		GalleryRefs:        []string{},
		CategoryIDs:        []string{},
		Packages:           []SessionPackage{},
		SessionDays:        []string{},
		AudienceTypes:      []string{},
		BatchTypes:         []string{},
		Certifications:     []Certification{},
		VerificationStatus: VerificationNone,
	}
}

func paginateCoaches(coaches []Coach, limit, offset int) []Coach {
	if offset >= len(coaches) {
		return []Coach{}
	}
	end := offset + limit
	if end > len(coaches) {
		end = len(coaches)
	}
	page := coaches[offset:end]
	out := make([]Coach, len(page))
	copy(out, page)
	return out
}

// parseLimitOffset implements the pagination convention from CLAUDE.md:
// limit (default 20, max 100), offset (default 0).
func parseLimitOffset(r *http.Request) (limit, offset int) {
	limit = defaultLimit
	offset = 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			offset = n
		}
	}
	return limit, offset
}

func parseOptionalString(r *http.Request, param string) *string {
	v := r.URL.Query().Get(param)
	if v == "" {
		return nil
	}
	return &v
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
