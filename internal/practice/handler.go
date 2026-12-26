package practice

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
)

const maxTextLen = 200

type Handler struct {
	repo     *Repository
	authRepo *auth.Repository
}

func NewHandler(repo *Repository, authRepo *auth.Repository) *Handler {
	return &Handler{repo: repo, authRepo: authRepo}
}

// listOpen handles GET /me/practice-tasks: what the caller has left to do as a
// learner, with who gave it to them.
func (h *Handler) listOpen(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	limit, offset := pagination(r)
	tasks, total, err := h.repo.ListOpen(r.Context(), u.ID, limit, offset)
	respond(w, r, http.StatusOK, map[string]any{"items": tasks, "total": total}, err)
}

// list handles GET /threads/{id}/practice-tasks, for both sides.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	userID, threadID, ok := ids(w, r, errThreadNotFound)
	if !ok {
		return
	}
	limit, offset := pagination(r)
	tasks, total, err := h.repo.List(r.Context(), userID, threadID, limit, offset)
	respond(w, r, http.StatusOK, map[string]any{"items": tasks, "total": total}, err)
}

// add handles POST /threads/{id}/practice-tasks with {"text": "...", "requestId": "..."}.
func (h *Handler) add(w http.ResponseWriter, r *http.Request) {
	userID, threadID, ok := ids(w, r, errThreadNotFound)
	if !ok {
		return
	}
	var body struct {
		Text      string     `json:"text"`
		RequestID *uuid.UUID `json:"requestId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.RequestID == nil {
		apierror.Write(w, r, apierror.Validation("text and requestId are required"))
		return
	}
	text := strings.TrimSpace(body.Text)
	if n := utf8.RuneCountInString(text); n == 0 || n > maxTextLen {
		apierror.Write(w, r, apierror.Validation(fmt.Sprintf("text must have 1 to %d characters", maxTextLen)))
		return
	}
	task, isNew, err := h.repo.Add(r.Context(), userID, threadID, *body.RequestID, text)
	status := http.StatusOK
	if isNew {
		status = http.StatusCreated
	}
	respond(w, r, status, task, err)
}

// remove handles DELETE /practice-tasks/{id}.
func (h *Handler) remove(w http.ResponseWriter, r *http.Request) {
	userID, taskID, ok := ids(w, r, errTaskNotFound)
	if !ok {
		return
	}
	if err := h.repo.Remove(r.Context(), userID, taskID); err != nil {
		apierror.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putDone handles PUT /practice-tasks/{id}/done with {"done": true}.
func (h *Handler) putDone(w http.ResponseWriter, r *http.Request) {
	userID, taskID, ok := ids(w, r, errTaskNotFound)
	if !ok {
		return
	}
	var body struct {
		Done *bool `json:"done"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Done == nil {
		apierror.Write(w, r, apierror.Validation("done is required"))
		return
	}
	task, err := h.repo.SetDone(r.Context(), userID, taskID, *body.Done)
	respond(w, r, http.StatusOK, task, err)
}

// ids returns the caller and the id in the path, which is notFound if it isn't one.
func ids(w http.ResponseWriter, r *http.Request, notFound error) (userID, id uuid.UUID, ok bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return uuid.Nil, uuid.Nil, false
	}
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		apierror.Write(w, r, notFound)
		return uuid.Nil, uuid.Nil, false
	}
	return u.ID, id, true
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

func respond(w http.ResponseWriter, r *http.Request, status int, body any, err error) {
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
