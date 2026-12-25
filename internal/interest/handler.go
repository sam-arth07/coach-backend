package interest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// interestRepository is the subset of *Repository the handler needs. It
// exists so tests can substitute a fake without a live DB — NewHandler still
// takes the concrete *Repository, satisfying this interface.
type interestRepository interface {
	CoachExists(ctx context.Context, coachID uuid.UUID) (bool, error)
	CreateInterest(ctx context.Context, coachID, coacheeID uuid.UUID, serviceName, message string, consentGiven bool, requestID *uuid.UUID) (row sqlcgen.Interest, created bool, err error)
}

type Handler struct {
	repo     interestRepository
	authRepo *auth.Repository
}

func NewHandler(repo *Repository, authRepo *auth.Repository) *Handler {
	return &Handler{repo: repo, authRepo: authRepo}
}

// createInterestRequest mirrors the client's submit(coachId, coachName,
// serviceName, message, consent) call (guide §5.5). coachName is accepted
// but intentionally discarded: the guide's §3 InterestRequest model has no
// such field — the client only needs it for local UI, not persistence.
type createInterestRequest struct {
	CoachID      string `json:"coachId"`
	CoachName    string `json:"coachName"`
	ServiceName  string `json:"serviceName"`
	Message      string `json:"message"`
	ConsentGiven bool   `json:"consentGiven"`
	// RequestID is optional. A client that repeats a request with the same id
	// gets the interest it already sent (200) and not a second one (201).
	RequestID *uuid.UUID `json:"requestId"`
}

func (h *Handler) createInterest(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	h.handleCreate(w, r, u)
}

// handleCreate does the actual work given an already-resolved caller. Split
// out from createInterest so tests can exercise it without needing to fake
// auth's unexported request-context key.
func (h *Handler) handleCreate(w http.ResponseWriter, r *http.Request, caller auth.User) {
	// Same gate as POST /threads: an interest opens a conversation, and only
	// COACHEE holders can read that side of the inbox.
	if !auth.HasRole(caller, "COACHEE") {
		apierror.Write(w, r, apierror.Forbidden("you must hold the COACHEE role to send an interest"))
		return
	}

	var req createInterestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}

	if req.ServiceName == "" {
		apierror.Write(w, r, apierror.Validation("serviceName is required"))
		return
	}

	message := strings.TrimSpace(req.Message)
	if message == "" {
		apierror.Write(w, r, apierror.Validation("message is required"))
		return
	}

	coachID, err := uuid.Parse(req.CoachID)
	if err != nil {
		apierror.Write(w, r, apierror.Validation("coachId is invalid"))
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

	// consentGiven is never defaulted or coerced — stored exactly as the
	// caller sent it, including false (guide §9: a non-consented interest
	// is still a valid row, just flagged, not a validation error). Consent
	// covers sharing contact details; the conversation exposes only a name,
	// so it opens either way.
	row, created, err := h.repo.CreateInterest(r.Context(), coachID, caller.ID, req.ServiceName, message, req.ConsentGiven, req.RequestID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, toInterestRequest(row))
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
