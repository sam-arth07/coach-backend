package booking

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/internal/platform/storage"
)

// maxTextLen bounds a note or a reason, in characters.
const maxTextLen = 1000

type Handler struct {
	repo     *Repository
	authRepo *auth.Repository
	refs     storage.Refs
}

func NewHandler(repo *Repository, authRepo *auth.Repository, refs storage.Refs) *Handler {
	return &Handler{repo: repo, authRepo: authRepo, refs: refs}
}

func (h *Handler) getHours(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACH")
	if !ok {
		return
	}
	hours, err := h.repo.GetHours(r.Context(), u.ID)
	respond(w, r, http.StatusOK, hours, err)
}

func (h *Handler) putHours(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACH")
	if !ok {
		return
	}
	var hours Hours
	if err := json.NewDecoder(r.Body).Decode(&hours); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	if err := validateHours(&hours); err != nil {
		apierror.Write(w, r, err)
		return
	}
	if err := h.repo.SetHours(r.Context(), u.ID, hours); err != nil {
		apierror.Write(w, r, err)
		return
	}
	saved, err := h.repo.GetHours(r.Context(), u.ID)
	respond(w, r, http.StatusOK, saved, err)
}

func (h *Handler) getTimes(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACH")
	if !ok {
		return
	}
	times, err := h.repo.Times(r.Context(), u.ID)
	respond(w, r, http.StatusOK, times, err)
}

// putTime handles PUT /me/session-times/{startsAtEpochMs} with {"closed": true|false}.
func (h *Handler) putTime(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACH")
	if !ok {
		return
	}
	startsAt, err := strconv.ParseInt(chi.URLParam(r, "startsAtEpochMs"), 10, 64)
	if err != nil {
		apierror.Write(w, r, apierror.Validation("startsAtEpochMs must be a number"))
		return
	}
	var body struct {
		Closed *bool `json:"closed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Closed == nil {
		apierror.Write(w, r, apierror.Validation("closed must be true or false"))
		return
	}
	if err := h.repo.SetClosed(r.Context(), u.ID, time.UnixMilli(startsAt), *body.Closed); err != nil {
		apierror.Write(w, r, err)
		return
	}
	times, err := h.repo.Times(r.Context(), u.ID)
	respond(w, r, http.StatusOK, times, err)
}

// getSlots is public like the rest of a coach's page.
func (h *Handler) getSlots(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "coach not found")
	if !ok {
		return
	}
	slots, err := h.repo.FreeSlots(r.Context(), id)
	respond(w, r, http.StatusOK, slots, err)
}

// getLaterSlots handles GET /coaches/{id}/later-slots?startsAtEpochMs=, the weeks
// after that time in which the coach is free at the same time.
func (h *Handler) getLaterSlots(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "coach not found")
	if !ok {
		return
	}
	startsAt, err := strconv.ParseInt(r.URL.Query().Get("startsAtEpochMs"), 10, 64)
	if err != nil {
		apierror.Write(w, r, apierror.Validation("startsAtEpochMs must be a number"))
		return
	}
	slots, err := h.repo.LaterSlots(r.Context(), id, time.UnixMilli(startsAt))
	respond(w, r, http.StatusOK, slots, err)
}

// getSuggestedSlots handles GET /coaches/{id}/suggested-slots, the times the coach
// suggested to the caller. They can be outside the coach's hours, so not in getSlots.
func (h *Handler) getSuggestedSlots(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACHEE")
	if !ok {
		return
	}
	id, ok := pathID(w, r, "coach not found")
	if !ok {
		return
	}
	slots, err := h.repo.SuggestedSlots(r.Context(), id, u.ID)
	respond(w, r, http.StatusOK, slots, err)
}

// getNextFree handles GET /coaches/next-free?timeZone=, for the lists of coaches. Public
// like those. Without the time zone, which older apps leave out, there is no freeAt.
func (h *Handler) getNextFree(w http.ResponseWriter, r *http.Request) {
	var loc *time.Location
	if name := r.URL.Query().Get("timeZone"); name != "" {
		if err := validateTimeZone(name); err != nil {
			apierror.Write(w, r, err)
			return
		}
		loc, _ = time.LoadLocation(name)
	}
	times, err := h.repo.NextFreeTimes(r.Context(), loc)
	respond(w, r, http.StatusOK, times, err)
}

type createRequest struct {
	CoachID         uuid.UUID `json:"coachId"`
	StartsAtEpochMs int64     `json:"startsAtEpochMs"`
	// LaterStartsAtEpochMs are times from later-slots, booked along with it or not at all.
	LaterStartsAtEpochMs []int64    `json:"laterStartsAtEpochMs"`
	DeliveryMode         string     `json:"deliveryMode"`
	Note                 string     `json:"note"`
	RequestID            *uuid.UUID `json:"requestId"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACHEE")
	if !ok {
		return
	}
	var req createRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	note, err := trimmed("note", req.Note)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	slices.Sort(req.LaterStartsAtEpochMs)
	var later []time.Time
	for _, ms := range slices.Compact(req.LaterStartsAtEpochMs) {
		later = append(later, time.UnixMilli(ms))
	}
	b, created, err := h.repo.Create(r.Context(), request{
		coachID: req.CoachID, coacheeID: u.ID, startsAt: time.UnixMilli(req.StartsAtEpochMs), later: later,
		deliveryMode: req.DeliveryMode, note: note, requestID: req.RequestID,
	})
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	respond(w, r, status, toBooking(b, h.refs), err)
}

// list handles GET /me/bookings?as=coach|coachee&when=upcoming|past|unpaid. Only
// a coach has a list of unpaid ones.
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	role, ok := roleAs(w, r)
	if !ok {
		return
	}
	when := query.Get("when")
	if when != "upcoming" && when != "past" && (when != "unpaid" || role != "COACH") {
		apierror.Write(w, r, apierror.Validation("when must be 'upcoming' or 'past', or 'unpaid' as the coach"))
		return
	}
	u, ok := caller(w, r, role)
	if !ok {
		return
	}
	limit, offset := pagination(r)
	var rows []sqlcgen.BookingDetail
	var total int64
	var err error
	if when == "unpaid" {
		rows, total, err = h.repo.ListUnpaid(r.Context(), u.ID, limit, offset)
	} else {
		rows, total, err = h.repo.List(r.Context(), u.ID, role == "COACH", when == "upcoming", limit, offset)
	}
	items := make([]Booking, len(rows))
	for i, row := range rows {
		items[i] = toBooking(row, h.refs)
	}
	respond(w, r, http.StatusOK, map[string]any{"items": items, "total": total}, err)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if b, _, ok := h.participantBooking(w, r); ok {
		respond(w, r, http.StatusOK, toBooking(b, h.refs), nil)
	}
}

// cancel takes an optional {"reason": "..."} body.
func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	b, isCoach, ok := h.participantBooking(w, r)
	if !ok {
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	reason, err := trimmed("reason", body.Reason)
	if err != nil {
		apierror.Write(w, r, err)
		return
	}
	after, err := h.repo.Cancel(r.Context(), b, isCoach, reason)
	respond(w, r, http.StatusOK, toBooking(after, h.refs), err)
}

// putPaid handles PUT /bookings/{id}/paid with {"paid": true|false}.
func (h *Handler) putPaid(w http.ResponseWriter, r *http.Request) {
	b, isCoach, ok := h.participantBooking(w, r)
	if !ok {
		return
	}
	if !isCoach {
		apierror.Write(w, r, apierror.Forbidden("only the coach can say whether a session was paid"))
		return
	}
	var body struct {
		Paid *bool `json:"paid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Paid == nil {
		apierror.Write(w, r, apierror.Validation("paid must be true or false"))
		return
	}
	after, err := h.repo.SetPaid(r.Context(), b.ID, *body.Paid)
	respond(w, r, http.StatusOK, toBooking(after, h.refs), err)
}

func (h *Handler) getEarnings(w http.ResponseWriter, r *http.Request) {
	u, ok := caller(w, r, "COACH")
	if !ok {
		return
	}
	earnings, err := h.repo.Earnings(r.Context(), u.ID)
	respond(w, r, http.StatusOK, earnings, err)
}

// getProgress handles GET /me/progress?as=coach|coachee&timeZone=.
func (h *Handler) getProgress(w http.ResponseWriter, r *http.Request) {
	role, ok := roleAs(w, r)
	if !ok {
		return
	}
	u, ok := caller(w, r, role)
	if !ok {
		return
	}
	timeZone := r.URL.Query().Get("timeZone")
	if err := validateTimeZone(timeZone); err != nil {
		apierror.Write(w, r, err)
		return
	}
	progress, err := h.repo.Progress(r.Context(), u.ID, role == "COACH", timeZone)
	respond(w, r, http.StatusOK, progress, err)
}

// getSlotsToMove handles GET /bookings/{id}/slots.
func (h *Handler) getSlotsToMove(w http.ResponseWriter, r *http.Request) {
	if b, ok := h.movableBooking(w, r); ok {
		slots, err := h.repo.SlotsToMove(r.Context(), b)
		respond(w, r, http.StatusOK, slots, err)
	}
}

// move handles POST /bookings/{id}/move.
func (h *Handler) move(w http.ResponseWriter, r *http.Request) {
	b, ok := h.movableBooking(w, r)
	if !ok {
		return
	}
	var body struct {
		StartsAtEpochMs int64 `json:"startsAtEpochMs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apierror.Write(w, r, apierror.Validation("invalid request body"))
		return
	}
	after, err := h.repo.Move(r.Context(), b, time.UnixMilli(body.StartsAtEpochMs))
	respond(w, r, http.StatusOK, toBooking(after, h.refs), err)
}

// movableBooking is participantBooking for the learner only: the coach doesn't
// know when they are free.
func (h *Handler) movableBooking(w http.ResponseWriter, r *http.Request) (sqlcgen.BookingDetail, bool) {
	b, isCoach, ok := h.participantBooking(w, r)
	if ok && isCoach {
		apierror.Write(w, r, apierror.Forbidden("only the learner can move a session"))
		return b, false
	}
	return b, ok
}

// participantBooking loads the booking in the path and says which side the
// caller is on. Anyone else gets a 403, as with threads.
func (h *Handler) participantBooking(w http.ResponseWriter, r *http.Request) (b sqlcgen.BookingDetail, isCoach, ok bool) {
	u, signedIn := auth.UserFromContext(r.Context())
	if !signedIn {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return b, false, false
	}
	id, ok := pathID(w, r, "session not found")
	if !ok {
		return b, false, false
	}
	b, err := h.repo.Get(r.Context(), id)
	if err != nil {
		apierror.Write(w, r, err)
		return b, false, false
	}
	if u.ID != b.CoachUserID && u.ID != b.CoacheeUserID {
		apierror.Write(w, r, apierror.Forbidden("this is not your session"))
		return b, false, false
	}
	return b, u.ID == b.CoachUserID, true
}

// roleAs reads which side of their sessions the caller asks about.
func roleAs(w http.ResponseWriter, r *http.Request) (string, bool) {
	role, ok := map[string]string{"coach": "COACH", "coachee": "COACHEE"}[r.URL.Query().Get("as")]
	if !ok {
		apierror.Write(w, r, apierror.Validation("as must be 'coach' or 'coachee'"))
	}
	return role, ok
}

func caller(w http.ResponseWriter, r *http.Request, role string) (auth.User, bool) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return auth.User{}, false
	}
	if !auth.HasRole(u, role) {
		apierror.Write(w, r, apierror.Forbidden("you do not hold the "+role+" role"))
		return auth.User{}, false
	}
	return u, true
}

func pathID(w http.ResponseWriter, r *http.Request, notFound string) (uuid.UUID, bool) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		apierror.Write(w, r, apierror.NotFound(notFound))
		return uuid.Nil, false
	}
	return id, true
}

func trimmed(field, text string) (string, error) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > maxTextLen {
		return "", apierror.Validation(field + " is too long")
	}
	return text, nil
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
