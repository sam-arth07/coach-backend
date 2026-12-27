package messaging

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/internal/platform/storage"
)

type Handler struct {
	repo     *Repository
	authRepo *auth.Repository
	refs     storage.Refs
	calendar Calendar
}

// Calendar knows when a coach can be booked. Implemented by internal/booking.
type Calendar interface {
	// SuggestionText words a suggestion to meet at startsAt. It fails if that is
	// not a free time of the coach.
	SuggestionText(ctx context.Context, coachUserID uuid.UUID, startsAt time.Time) (string, error)
	// WithdrawalText words taking that back.
	WithdrawalText(ctx context.Context, coachUserID uuid.UUID, startsAt time.Time) (string, error)
	// CheckSuggested fails if there is no such suggestion to take back, for
	// example because the learner has booked it.
	CheckSuggested(ctx context.Context, tx pgx.Tx, coachUserID, coacheeUserID uuid.UUID, startsAt time.Time) error
}

func NewHandler(repo *Repository, authRepo *auth.Repository, refs storage.Refs, calendar Calendar) *Handler {
	return &Handler{repo: repo, authRepo: authRepo, refs: refs, calendar: calendar}
}

func (h *Handler) toQueryThread(t ThreadWithNames, asCoach bool) QueryThread {
	var seenUntil *int64
	if t.NewestSentAt.Valid && !unreadForViewer(t.UnreadByCoach, t.UnreadByCoachee, !asCoach) {
		ms := t.NewestSentAt.Time.UnixMilli()
		seenUntil = &ms
	}
	photoKey := t.CoachPhotoRef
	if asCoach {
		photoKey = t.CoacheePhotoRef
	}
	return QueryThread{
		ID:                   t.ID.String(),
		CoachID:              t.CoachUserID.String(),
		CoachName:            t.CoachName,
		CoacheeName:          t.CoacheeName,
		PhotoRef:             h.refs.OptionalURL(photoKey),
		LastMessagePreview:   t.LastMessagePreview,
		LastMessageAtEpochMs: t.LastMessageAt.Time.UnixMilli(),
		Unread:               unreadForViewer(t.UnreadByCoach, t.UnreadByCoachee, asCoach),
		SeenUntilEpochMs:     seenUntil,
		AccountDeleted:       t.AccountDeleted,
	}
}

func (h *Handler) toQueryMessage(m sqlcgen.Message) QueryMessage {
	msg := QueryMessage{
		ID:            m.ID.String(),
		ThreadID:      m.ThreadID.String(),
		SenderIsCoach: m.SenderIsCoach,
		Text:          m.Text,
		PhotoRef:      h.refs.OptionalURL(m.PhotoKey),
		SentAtEpochMs: m.SentAt.Time.UnixMilli(),
	}
	if m.SuggestedStartsAt.Valid {
		startsAt := m.SuggestedStartsAt.Time.UnixMilli()
		msg.SuggestedStartsAtEpochMs = &startsAt
	}
	if m.WithdrawnStartsAt.Valid {
		startsAt := m.WithdrawnStartsAt.Time.UnixMilli()
		msg.WithdrawnStartsAtEpochMs = &startsAt
	}
	return msg
}

// pagination reads the shared limit/offset query params (CLAUDE.md's
// pagination convention): limit default 20 max 100, offset default 0.
func pagination(r *http.Request) (limit, offset int32) {
	limit, offset = 20, 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 {
			limit = int32(n)
		}
	}
	if limit > 100 {
		limit = 100
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n >= 0 {
			offset = int32(n)
		}
	}
	return limit, offset
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// listThreads handles GET /me/threads?as=coach|coachee&q=&limit=&offset=.
// q is a part of the other person's name.
func (h *Handler) listThreads(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	as := r.URL.Query().Get("as")
	var requiredRole string
	switch as {
	case "coach":
		requiredRole = "COACH"
	case "coachee":
		requiredRole = "COACHEE"
	default:
		apierror.Write(w, r, apierror.Validation("as must be 'coach' or 'coachee'"))
		return
	}
	// The `as` param picks which side of the caller's own identity to query
	// as — a user can hold both roles (CLAUDE.md identity model) — but the
	// caller must actually hold that role, or this would let a coach peek
	// at "my threads as a coachee" they never earned.
	if !auth.HasRole(u, requiredRole) {
		apierror.Write(w, r, apierror.Forbidden("you do not hold the "+requiredRole+" role"))
		return
	}

	limit, offset := pagination(r)
	namePart := strings.TrimSpace(r.URL.Query().Get("q"))

	var (
		rows  []ThreadWithNames
		total int64
		err   error
	)
	asCoach := as == "coach"
	if asCoach {
		rows, total, err = h.repo.ListThreadsAsCoach(r.Context(), u.ID, namePart, limit, offset)
	} else {
		rows, total, err = h.repo.ListThreadsAsCoachee(r.Context(), u.ID, namePart, limit, offset)
	}
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	items := make([]QueryThread, len(rows))
	for i, row := range rows {
		items[i] = h.toQueryThread(row, asCoach)
	}
	writeJSON(w, http.StatusOK, listResponse[QueryThread]{Items: items, Total: total})
}

// getThread handles GET /threads/{id}, for opening a chat that is too far down
// the caller's list to be on the page they have. Unlike fetching its messages,
// this doesn't mark it as read.
func (h *Handler) getThread(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	threadID, err := parseThreadID(r)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	thread, err := h.repo.GetThreadWithNames(r.Context(), threadID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	isCoach, isParticipant := participantRole(u.ID, thread.CoachUserID, thread.CoacheeUserID)
	if !isParticipant {
		apierror.Write(w, r, apierror.ErrForbidden)
		return
	}
	writeJSON(w, http.StatusOK, h.toQueryThread(thread, isCoach))
}

// threadStats handles GET /me/threads/stats. Coaches only: it's the summary on
// their home screen, and it covers every thread rather than one page of them.
func (h *Handler) threadStats(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	if !auth.HasRole(u, "COACH") {
		apierror.Write(w, r, apierror.Forbidden("you do not hold the COACH role"))
		return
	}
	row, err := h.repo.CoachThreadStats(r.Context(), u.ID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	stats := ThreadStats{Total: row.Total, Unread: row.Unread, Replied: row.Replied}
	if row.Answerable > 0 {
		percent := ReplyRatePercent(row.Answerable, row.Replied)
		stats.ReplyRatePercent = &percent
	}
	writeJSON(w, http.StatusOK, stats)
}

// parseThreadID reads the {id} URL param. A malformed id can never match a
// real thread, so it's reported the same as "not found" rather than a 422 —
// the caller learns nothing more from the distinction.
func parseThreadID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return uuid.UUID{}, apierror.NotFound("thread not found")
	}
	return id, nil
}

// getMessages handles GET /threads/{id}/messages?after=<message id>. Without
// after it returns the whole conversation, with it only what came later.
// Clients must take after from an earlier response of this endpoint, not from
// sendMessage: a reply that arrived just before their own message would be skipped.
// Side effect (guide §5.7): marks the thread read for the caller's own side only.
func (h *Handler) getMessages(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	threadID, err := parseThreadID(r)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	thread, err := h.repo.GetThreadByID(r.Context(), threadID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	isCoach, isParticipant := participantRole(u.ID, thread.CoachUserID, thread.CoacheeUserID)
	if !isParticipant {
		// Authenticated but not a participant: 403, not 404 — the caller is
		// allowed to know the thread exists, just not to read it (guide §8).
		apierror.Write(w, r, apierror.ErrForbidden)
		return
	}

	var after *uuid.UUID
	if v := r.URL.Query().Get("after"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			apierror.Write(w, r, apierror.Validation("after must be a message id"))
			return
		}
		after = &id
	}

	msgs, err := h.repo.MarkReadAndListMessages(r.Context(), threadID, isCoach, after)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	out := make([]QueryMessage, len(msgs))
	for i, m := range msgs {
		out[i] = h.toQueryMessage(m)
	}
	writeJSON(w, http.StatusOK, out)
}

// hasReply handles GET /threads/{id}/has-reply. Deliberately read-only — no
// mark-read side effect — so the coach dashboard's reply-rate stat can check
// status without the side effect of getMessages (guide §5.7).
func (h *Handler) hasReply(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	threadID, err := parseThreadID(r)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	thread, err := h.repo.GetThreadByID(r.Context(), threadID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	if _, isParticipant := participantRole(u.ID, thread.CoachUserID, thread.CoacheeUserID); !isParticipant {
		apierror.Write(w, r, apierror.ErrForbidden)
		return
	}

	has, err := h.repo.HasCoachReply(r.Context(), threadID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"hasReply": has})
}

// sendMessageRequest holds a text, a photo, a suggested time or one that is taken back.
type sendMessageRequest struct {
	Text string `json:"text"`
	// PhotoRef is one the caller got from POST /media/presign and uploaded.
	PhotoRef *string `json:"photoRef"`
	// SuggestedStartsAtEpochMs is a time the coach can teach at, who is the only one
	// to suggest any. The learner answers by booking it.
	SuggestedStartsAtEpochMs *int64 `json:"suggestedStartsAtEpochMs"`
	// WithdrawnStartsAtEpochMs is a time the coach suggested and takes back.
	WithdrawnStartsAtEpochMs *int64 `json:"withdrawnStartsAtEpochMs"`
	// RequestID is optional. A client that repeats a request with the same id
	// gets the message it already sent (200) and not a second one (201).
	RequestID *uuid.UUID `json:"requestId"`
}

// sendMessage handles POST /threads/{id}/messages. senderIsCoach is never
// read from the request body — it's derived from comparing the caller's
// session identity to the thread's coach_user_id/coachee_user_id (CLAUDE.md:
// "never trust a client-supplied field for who the caller is").
func (h *Handler) sendMessage(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}

	threadID, err := parseThreadID(r)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	var req sendMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}

	thread, err := h.repo.GetThreadByID(r.Context(), threadID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	isCoach, isParticipant := participantRole(u.ID, thread.CoachUserID, thread.CoacheeUserID)
	if !isParticipant {
		apierror.Write(w, r, apierror.ErrForbidden)
		return
	}

	// Before anything else is checked: what was fine when the first attempt was
	// stored, such as a suggested time, may not be any more.
	requestID := optionalUUID(req.RequestID)
	if sent, err := h.repo.SentMessage(r.Context(), thread.ID, isCoach, requestID); err != nil {
		apierror.Write(w, r, err)
		return
	} else if sent != nil {
		writeJSON(w, http.StatusOK, h.toQueryMessage(*sent))
		return
	}

	body, err := h.messageBody(r.Context(), u.ID, thread, isCoach, req)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	msg, created, err := h.repo.SendMessage(r.Context(), thread, isCoach, body, requestID)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, h.toQueryMessage(msg))
}

func (h *Handler) messageBody(ctx context.Context, sender uuid.UUID, thread sqlcgen.Thread, isCoach bool, req sendMessageRequest) (Body, error) {
	text := strings.TrimSpace(req.Text)
	photoKey, err := h.refs.ClaimOptional(sender, req.PhotoRef)
	hasTime := req.SuggestedStartsAtEpochMs != nil || req.WithdrawnStartsAtEpochMs != nil
	switch {
	case err != nil:
		return Body{}, err
	case hasTime && (photoKey != nil || text != ""), req.SuggestedStartsAtEpochMs != nil && req.WithdrawnStartsAtEpochMs != nil:
		return Body{}, apierror.Validation("suggest a time, or take it back, in a message of its own")
	case hasTime && !isCoach:
		return Body{}, apierror.Forbidden("only the coach suggests times, a learner books one")
	case req.SuggestedStartsAtEpochMs != nil:
		startsAt := time.UnixMilli(*req.SuggestedStartsAtEpochMs)
		text, err := h.calendar.SuggestionText(ctx, thread.CoachUserID, startsAt)
		return SuggestionBody(startsAt, text), err
	case req.WithdrawnStartsAtEpochMs != nil:
		startsAt := time.UnixMilli(*req.WithdrawnStartsAtEpochMs)
		text, err := h.calendar.WithdrawalText(ctx, thread.CoachUserID, startsAt)
		return WithdrawalBody(startsAt, text, func(ctx context.Context, tx pgx.Tx) error {
			return h.calendar.CheckSuggested(ctx, tx, thread.CoachUserID, thread.CoacheeUserID, startsAt)
		}), err
	case photoKey != nil && text != "":
		return Body{}, apierror.Validation("send a photo and a text as two messages")
	case photoKey != nil:
		return PhotoBody(*photoKey), nil
	case text == "":
		return Body{}, apierror.Validation("text is required")
	default:
		return TextBody(text), nil
	}
}

func optionalUUID(id *uuid.UUID) pgtype.UUID {
	if id == nil {
		return pgtype.UUID{}
	}
	return pgtype.UUID{Bytes: *id, Valid: true}
}

type createThreadRequest struct {
	CoachID   string `json:"coachId"`
	CoachName string `json:"coachName"`
	// CoacheeName is a client-supplied display hint only (same situation as
	// InterestRequest in the interest domain) — coachee_profiles.name is the
	// source of truth read back via the join in toQueryThread. We don't
	// persist it.
	CoacheeName  string `json:"coacheeName"`
	FirstMessage string `json:"firstMessage"`
}

// createThread handles POST /threads. Authed as a coachee. There is one thread
// per (coach, coachee): the first call creates it, later calls append their
// message to it, so nothing the coachee wrote is dropped.
func (h *Handler) createThread(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	if !auth.HasRole(u, "COACHEE") {
		apierror.Write(w, r, apierror.Forbidden("you must hold the COACHEE role to start a thread"))
		return
	}

	var req createThreadRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	firstMessage := strings.TrimSpace(req.FirstMessage)
	if firstMessage == "" {
		apierror.Write(w, r, apierror.Validation("firstMessage is required"))
		return
	}
	coachID, err := uuid.Parse(req.CoachID)
	if err != nil {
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

	result, err := h.repo.CreateOrAppendThread(r.Context(), coachID, u.ID, firstMessage)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}

	status := http.StatusOK
	if result.Created {
		status = http.StatusCreated
	}
	// The caller is always the coachee here (role-gated above).
	writeJSON(w, status, h.toQueryThread(result.Thread, false))
}
