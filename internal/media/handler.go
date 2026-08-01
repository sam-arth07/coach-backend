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
	authRepo *auth.Repository
}

func NewHandler(storageClient *storage.Client, authRepo *auth.Repository) *Handler {
	return &Handler{svc: NewService(storageClient), authRepo: authRepo}
}

func (h *Handler) RegisterRoutes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(h.authRepo.Middleware())
		r.Post("/media/presign", h.presign)
	})
}

type presignRequest struct {
	ContentType string `json:"contentType"`
}

type presignResponse struct {
	UploadURL string `json:"uploadUrl"`
	Ref       string `json:"ref"`
}

// presign issues a short-lived presigned PUT URL for the caller to upload a
// profile-photo-shaped image directly to object storage. Any signed-in user
// may call this (no role restriction) — the resulting ref is generic and
// gets attached to whatever field the caller (or another domain, e.g.
// internal/coach setting Coach.photoUrl) points at it.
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
