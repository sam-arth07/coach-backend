package learner

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/storage"
)

const maxNoteLen = 2000

type Handler struct {
	repo     *Repository
	authRepo *auth.Repository
	refs     storage.Refs
}

func NewHandler(repo *Repository, authRepo *auth.Repository, refs storage.Refs) *Handler {
	return &Handler{repo: repo, authRepo: authRepo, refs: refs}
}

// get handles GET /me/learners/{threadId}.
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	coachID, threadID, ok := ids(w, r)
	if !ok {
		return
	}
	learner, err := h.repo.Get(r.Context(), coachID, threadID)
	respond(w, r, learner, err)
}

// putNote handles PUT /me/learners/{threadId}/note. An empty text removes the note.
func (h *Handler) putNote(w http.ResponseWriter, r *http.Request) {
	coachID, threadID, ok := ids(w, r)
	if !ok {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	text := strings.TrimSpace(body.Text)
	if utf8.RuneCountInString(text) > maxNoteLen {
		apierror.Write(w, r, apierror.Validation("the note is too long"))
		return
	}
	learner, err := h.repo.SaveNote(r.Context(), coachID, threadID, text)
	respond(w, r, learner, err)
}

func ids(w http.ResponseWriter, r *http.Request) (coachID, threadID uuid.UUID, ok bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return uuid.Nil, uuid.Nil, false
	}
	threadID, err := uuid.Parse(chi.URLParam(r, "threadId"))
	if err != nil {
		apierror.Write(w, r, errNotFound)
		return uuid.Nil, uuid.Nil, false
	}
	return u.ID, threadID, true
}

func respond(w http.ResponseWriter, r *http.Request, body any, err error) {
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
