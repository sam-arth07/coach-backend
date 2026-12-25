package coachee

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/internal/platform/storage"
)

// fakeRepo is an in-memory stand-in for *Repository, keyed by user id, so
// handler tests don't need a live Postgres instance.
type fakeRepo struct {
	rows map[uuid.UUID]sqlcgen.CoacheeProfile
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{rows: map[uuid.UUID]sqlcgen.CoacheeProfile{}}
}

func (f *fakeRepo) GetProfile(_ context.Context, userID uuid.UUID) (sqlcgen.CoacheeProfile, error) {
	row, ok := f.rows[userID]
	if !ok {
		return sqlcgen.CoacheeProfile{}, pgx.ErrNoRows
	}
	return row, nil
}

func (f *fakeRepo) UpsertProfile(_ context.Context, arg sqlcgen.UpsertCoacheeProfileParams) (sqlcgen.CoacheeProfile, error) {
	row := sqlcgen.CoacheeProfile{
		UserID:   arg.UserID,
		Name:     arg.Name,
		PhotoRef: arg.PhotoRef,
		Location: arg.Location,
	}
	f.rows[arg.UserID] = row
	return row, nil
}

func TestFetchProfile_NoRowYet_ReturnsZeroValueTemplate(t *testing.T) {
	h := &Handler{repo: newFakeRepo()}
	u := auth.User{ID: uuid.New(), Roles: []string{"COACHEE"}}

	got, err := h.fetchProfile(context.Background(), u)
	if err != nil {
		t.Fatalf("fetchProfile returned error: %v", err)
	}
	want := CoacheeProfile{Name: "", PhotoRef: nil, Location: ""}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestFetchProfile_ForbiddenWithoutCoacheeRole(t *testing.T) {
	h := &Handler{repo: newFakeRepo()}
	u := auth.User{ID: uuid.New(), Roles: []string{"COACH"}}

	_, err := h.fetchProfile(context.Background(), u)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var apiErr *apierror.Error
	if !isAPIError(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		t.Fatalf("got error %v, want *apierror.Error with status 403", err)
	}
}

func TestSaveProfile_UpsertsAndRoundTripsThroughFetch(t *testing.T) {
	repo := newFakeRepo()
	h := &Handler{repo: repo}
	u := auth.User{ID: uuid.New(), Roles: []string{"COACHEE"}}

	photoRef := "/" + string(storage.NewKey(u.ID, ".jpg"))
	req := putProfileRequest{Name: "Asha", PhotoRef: &photoRef, Location: "Pune"}

	saved, err := h.saveProfile(context.Background(), u, req)
	if err != nil {
		t.Fatalf("saveProfile returned error: %v", err)
	}
	want := CoacheeProfile{Name: "Asha", PhotoRef: &photoRef, Location: "Pune"}
	if saved.Name != want.Name || saved.Location != want.Location || saved.PhotoRef == nil || *saved.PhotoRef != *want.PhotoRef {
		t.Fatalf("saveProfile got %+v, want %+v", saved, want)
	}

	fetched, err := h.fetchProfile(context.Background(), u)
	if err != nil {
		t.Fatalf("fetchProfile after save returned error: %v", err)
	}
	if fetched.Name != want.Name || fetched.Location != want.Location || fetched.PhotoRef == nil || *fetched.PhotoRef != *want.PhotoRef {
		t.Fatalf("fetchProfile after save got %+v, want %+v", fetched, want)
	}
}

func TestSaveProfile_ForbiddenWithoutCoacheeRole(t *testing.T) {
	h := &Handler{repo: newFakeRepo()}
	u := auth.User{ID: uuid.New(), Roles: []string{"COACH"}}

	_, err := h.saveProfile(context.Background(), u, putProfileRequest{Name: "X"})
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	var apiErr *apierror.Error
	if !isAPIError(err, &apiErr) || apiErr.Status != http.StatusForbidden {
		t.Fatalf("got error %v, want *apierror.Error with status 403", err)
	}
}

// TestGetProfile_HTTP_UnauthenticatedReturns401 exercises the real
// http.HandlerFunc: a plain httptest request carries no auth.User in its
// context (that key is private to internal/auth, set only by
// Repository.Middleware), so auth.UserFromContext naturally reports "not
// found" here without needing to fake Clerk auth.
func TestGetProfile_HTTP_UnauthenticatedReturns401(t *testing.T) {
	h := &Handler{repo: newFakeRepo()}

	req := httptest.NewRequest(http.MethodGet, "/me/coachee-profile", nil)
	rec := httptest.NewRecorder()

	h.getProfile(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body = %s", rec.Code, rec.Body.String())
	}
	var body apierror.Error
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body: %v", err)
	}
	if body.Code != "UNAUTHORIZED" {
		t.Fatalf("error code = %q, want UNAUTHORIZED", body.Code)
	}
}

func TestPutProfile_HTTP_UnauthenticatedReturns401(t *testing.T) {
	h := &Handler{repo: newFakeRepo()}

	req := httptest.NewRequest(http.MethodPut, "/me/coachee-profile", nil)
	rec := httptest.NewRecorder()

	h.putProfile(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401; body = %s", rec.Code, rec.Body.String())
	}
}

func isAPIError(err error, target **apierror.Error) bool {
	return errors.As(err, target)
}
