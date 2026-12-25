package media

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/storage"
)

type Handler struct {
	svc      *Service
	store    storage.Store
	authRepo *auth.Repository
}

func NewHandler(store storage.Store, refs storage.Refs, authRepo *auth.Repository) *Handler {
	return &Handler{svc: NewService(store, refs), store: store, authRepo: authRepo}
}

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Post("/media/presign", h.presign)
	})
	// Public, like the coach profiles the photos appear on.
	r.Get("/media/{owner}/{file}", withKey(h.store.Serve))
	if disk, ok := h.store.(*storage.Disk); ok {
		r.Put("/media/{owner}/{file}", withKey(disk.Receive)) // the signed URL is the authorization
	}
}

func withKey(next func(http.ResponseWriter, *http.Request, storage.Key)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := storage.ParseKey("media/" + chi.URLParam(r, "owner") + "/" + chi.URLParam(r, "file"))
		if !ok {
			apierror.Write(w, r, apierror.NotFound("photo not found"))
			return
		}
		next(w, r, key)
	}
}

type presignRequest struct {
	ContentType string `json:"contentType"`
}

type presignResponse struct {
	UploadURL string `json:"uploadUrl"`
	Ref       string `json:"ref"`
}

// presign issues a short-lived upload URL. Any signed-in user may call this
// (no role restriction): the ref only matters once a profile points at it.
func (h *Handler) presign(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	var req presignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}

	uploadURL, ref, err := h.svc.Presign(r.Context(), u.ID, req.ContentType)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, presignResponse{UploadURL: uploadURL, Ref: ref})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
