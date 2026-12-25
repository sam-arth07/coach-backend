package interest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// fakeRepo is a minimal in-memory stand-in for *Repository, satisfying the
// interestRepository interface so the handler can be tested without a live
// DB (this repo's `go build`/`go vet` gate has no Postgres available).
type fakeRepo struct {
	coachExists   bool
	coachExistsFn func(ctx context.Context, coachID uuid.UUID) (bool, error)
	created       *sqlcgen.Interest
	createErr     error
	createCalls   int
}

func (f *fakeRepo) CoachExists(ctx context.Context, coachID uuid.UUID) (bool, error) {
	if f.coachExistsFn != nil {
		return f.coachExistsFn(ctx, coachID)
	}
	return f.coachExists, nil
}

func (f *fakeRepo) CreateInterest(ctx context.Context, coachID, coacheeID uuid.UUID, serviceName, message string, consentGiven bool, _ *uuid.UUID) (sqlcgen.Interest, bool, error) {
	f.createCalls++
	if f.createErr != nil {
		return sqlcgen.Interest{}, false, f.createErr
	}
	row := sqlcgen.Interest{
		ID:            uuid.New(),
		CoachUserID:   coachID,
		CoacheeUserID: pgtype.UUID{Bytes: coacheeID, Valid: true},
		ServiceName:   serviceName,
		Message:       message,
		ConsentGiven:  consentGiven,
		CreatedAt:     pgtype.Timestamptz{Time: time.UnixMilli(1_700_000_000_000), Valid: true},
	}
	f.created = &row
	return row, true, nil
}

func coachee(id uuid.UUID) auth.User {
	return auth.User{ID: id, Roles: []string{"COACHEE"}}
}

func newTestHandler(repo interestRepository) *Handler {
	return &Handler{repo: repo}
}

func doHandleCreate(t *testing.T, h *Handler, caller auth.User, body any) *httptest.ResponseRecorder {
	t.Helper()
	buf, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("marshal request body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/interests", bytes.NewReader(buf))
	w := httptest.NewRecorder()
	h.handleCreate(w, req, caller)
	return w
}

func TestCreateInterest_Success(t *testing.T) {
	coachID := uuid.New()
	coacheeID := uuid.New()
	repo := &fakeRepo{coachExists: true}
	h := newTestHandler(repo)

	w := doHandleCreate(t, h, coachee(coacheeID), createInterestRequest{
		CoachID:      coachID.String(),
		CoachName:    "Should Be Ignored",
		ServiceName:  "1:1 coaching",
		Message:      "Hi, interested in your program",
		ConsentGiven: false, // explicit false must survive, not get coerced to true
	})

	if w.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusCreated, w.Body.String())
	}
	if repo.createCalls != 1 {
		t.Fatalf("CreateInterest called %d times, want 1", repo.createCalls)
	}

	var got InterestRequest
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if got.CoachID != coachID.String() {
		t.Errorf("coachId = %q, want %q", got.CoachID, coachID.String())
	}
	if got.ServiceName != "1:1 coaching" {
		t.Errorf("serviceName = %q, want %q", got.ServiceName, "1:1 coaching")
	}
	if got.ConsentGiven != false {
		t.Errorf("consentGiven = %v, want false (must not be defaulted to true)", got.ConsentGiven)
	}
	if got.CreatedAtEpochMs != 1_700_000_000_000 {
		t.Errorf("createdAtEpochMs = %d, want %d", got.CreatedAtEpochMs, int64(1_700_000_000_000))
	}

	// coachName must never reach the repository layer / persisted row.
	raw := w.Body.String()
	if bytes.Contains([]byte(raw), []byte("coachName")) {
		t.Errorf("response leaked coachName, which the guide's InterestRequest model does not have: %s", raw)
	}
}

func TestCreateInterest_UnknownCoach_404(t *testing.T) {
	repo := &fakeRepo{coachExists: false}
	h := newTestHandler(repo)

	w := doHandleCreate(t, h, coachee(uuid.New()), createInterestRequest{
		CoachID:      uuid.New().String(),
		ServiceName:  "1:1 coaching",
		Message:      "Hi",
		ConsentGiven: true,
	})

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusNotFound, w.Body.String())
	}
	var apiErr apierror.Error
	if err := json.Unmarshal(w.Body.Bytes(), &apiErr); err != nil {
		t.Fatalf("unmarshal error body: %v", err)
	}
	if apiErr.Code != "NOT_FOUND" {
		t.Errorf("code = %q, want NOT_FOUND", apiErr.Code)
	}
	if repo.createCalls != 0 {
		t.Errorf("CreateInterest should not be called when coach is missing, got %d calls", repo.createCalls)
	}
}

func TestCreateInterest_InvalidCoachID_422(t *testing.T) {
	repo := &fakeRepo{coachExists: true}
	h := newTestHandler(repo)

	w := doHandleCreate(t, h, coachee(uuid.New()), createInterestRequest{
		CoachID:      "not-a-uuid",
		ServiceName:  "1:1 coaching",
		Message:      "Hi",
		ConsentGiven: true,
	})

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusUnprocessableEntity, w.Body.String())
	}
	if repo.createCalls != 0 {
		t.Errorf("CreateInterest should not be called for a malformed coachId, got %d calls", repo.createCalls)
	}
}

func TestCreateInterest_MissingServiceName_422(t *testing.T) {
	repo := &fakeRepo{coachExists: true}
	h := newTestHandler(repo)

	w := doHandleCreate(t, h, coachee(uuid.New()), createInterestRequest{
		CoachID:      uuid.New().String(),
		ServiceName:  "",
		Message:      "Hi",
		ConsentGiven: true,
	})

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusUnprocessableEntity, w.Body.String())
	}
}

func TestCreateInterest_BlankMessage_422(t *testing.T) {
	repo := &fakeRepo{coachExists: true}
	w := doHandleCreate(t, newTestHandler(repo), coachee(uuid.New()), createInterestRequest{
		CoachID:      uuid.New().String(),
		ServiceName:  "1:1 coaching",
		Message:      "  \n",
		ConsentGiven: true,
	})

	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusUnprocessableEntity, w.Body.String())
	}
	if repo.createCalls != 0 {
		t.Errorf("CreateInterest should not be called for a blank message, got %d calls", repo.createCalls)
	}
}

func TestCreateInterest_NotACoachee_403(t *testing.T) {
	repo := &fakeRepo{coachExists: true}
	caller := auth.User{ID: uuid.New(), Roles: []string{"COACH"}}
	w := doHandleCreate(t, newTestHandler(repo), caller, createInterestRequest{
		CoachID:      uuid.New().String(),
		ServiceName:  "1:1 coaching",
		Message:      "Hi",
		ConsentGiven: true,
	})

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusForbidden, w.Body.String())
	}
	if repo.createCalls != 0 {
		t.Errorf("CreateInterest should not be called without the COACHEE role, got %d calls", repo.createCalls)
	}
}

func TestCreateInterest_RepoError_500(t *testing.T) {
	repo := &fakeRepo{
		coachExistsFn: func(ctx context.Context, coachID uuid.UUID) (bool, error) {
			return false, pgx.ErrTxClosed // some unexpected non-ErrNoRows failure
		},
	}
	h := newTestHandler(repo)

	w := doHandleCreate(t, h, coachee(uuid.New()), createInterestRequest{
		CoachID:      uuid.New().String(),
		ServiceName:  "1:1 coaching",
		Message:      "Hi",
		ConsentGiven: true,
	})

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusInternalServerError, w.Body.String())
	}
}

func TestCreateInterest_NoAuthContext_401(t *testing.T) {
	repo := &fakeRepo{coachExists: true}
	h := newTestHandler(repo)

	buf, _ := json.Marshal(createInterestRequest{
		CoachID:      uuid.New().String(),
		ServiceName:  "1:1 coaching",
		Message:      "Hi",
		ConsentGiven: true,
	})
	req := httptest.NewRequest(http.MethodPost, "/interests", bytes.NewReader(buf))
	w := httptest.NewRecorder()

	h.createInterest(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusUnauthorized, w.Body.String())
	}
	if repo.createCalls != 0 {
		t.Errorf("CreateInterest should not be called without an authenticated caller, got %d calls", repo.createCalls)
	}
}
