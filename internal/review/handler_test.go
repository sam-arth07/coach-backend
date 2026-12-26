package review

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
)

// fakeStore is a hand-rolled reviewStore for testing the handler's
// validation/404 logic without a live Postgres connection.
type fakeStore struct {
	coachExists    bool
	coachExistsErr error

	saveCalled bool

	listRows []sqlcgen.ListReviewsByCoachRow
	total    int64
}

func (f *fakeStore) CoachExists(ctx context.Context, coachUserID uuid.UUID) (bool, error) {
	return f.coachExists, f.coachExistsErr
}

func (f *fakeStore) HasContacted(ctx context.Context, coachUserID, coacheeUserID uuid.UUID) (bool, error) {
	return true, nil
}

func (f *fakeStore) SaveReview(ctx context.Context, arg sqlcgen.UpsertReviewParams) (sqlcgen.UpsertReviewRow, error) {
	f.saveCalled = true
	return sqlcgen.UpsertReviewRow{ID: uuid.New(), CoachUserID: arg.CoachUserID, Rating: arg.Rating, Comment: arg.Comment, Created: true}, nil
}

func (f *fakeStore) GetReviewBy(context.Context, uuid.UUID, uuid.UUID) (*sqlcgen.GetReviewByCoacheeRow, error) {
	return nil, nil
}

func (f *fakeStore) ListReviews(ctx context.Context, coachUserID uuid.UUID, limit, offset int32) ([]sqlcgen.ListReviewsByCoachRow, error) {
	return f.listRows, nil
}

func (f *fakeStore) SetReply(context.Context, uuid.UUID, uuid.UUID, string) (bool, error) {
	return true, nil
}

func (f *fakeStore) CountReviews(ctx context.Context, coachUserID uuid.UUID) (int64, error) {
	return f.total, nil
}

// requestWithCoachID builds a request carrying a chi route context with the
// {coachId} URL param populated, the way the real router would, without
// needing to stand up the full RegisterRoutes chain (which would require a
// real Clerk-backed auth.Repository for the POST route).
func requestWithCoachID(method, coachID string, body any) *http.Request {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, "/coaches/"+coachID+"/reviews", &buf)

	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("coachId", coachID)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
}

func decodeError(t *testing.T, w *httptest.ResponseRecorder) apierror.Error {
	t.Helper()
	var got apierror.Error
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("response body is not a valid apierror.Error: %v (body: %s)", err, w.Body.String())
	}
	return got
}

func TestCreateReview_RatingOutOfRange(t *testing.T) {
	tests := []struct {
		name   string
		rating int
	}{
		{"zero", 0},
		{"negative", -1},
		{"above five", 6},
		{"way above five", 100},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := &fakeStore{coachExists: true} // coach exists; rating should still be rejected first
			h := &Handler{repo: store}

			req := requestWithCoachID(http.MethodPost, uuid.NewString(), createReviewRequest{
				Rating:  tt.rating,
				Comment: "great coach",
			})
			w := httptest.NewRecorder()

			h.createReview(w, req)

			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusUnprocessableEntity, w.Body.String())
			}
			got := decodeError(t, w)
			if got.Code != "VALIDATION_ERROR" {
				t.Errorf("code = %q, want VALIDATION_ERROR", got.Code)
			}
			if store.saveCalled {
				t.Error("SaveReview should not be called when rating validation fails")
			}
		})
	}
}

func TestCreateReview_ValidRatingBoundaries(t *testing.T) {
	// 1 and 5 are the inclusive boundaries and must NOT be rejected by
	// validation (they'll still 404 here since no auth user is attached to
	// the context in this unit test — that's fine, it proves validation let
	// them through).
	for _, rating := range []int{1, 5} {
		store := &fakeStore{coachExists: true}
		h := &Handler{repo: store}

		req := requestWithCoachID(http.MethodPost, uuid.NewString(), createReviewRequest{
			Rating:  rating,
			Comment: "great coach",
		})
		w := httptest.NewRecorder()

		h.createReview(w, req)

		got := decodeError(t, w)
		if got.Code == "VALIDATION_ERROR" {
			t.Errorf("rating %d should pass validation, got VALIDATION_ERROR", rating)
		}
	}
}

func TestCreateReview_CoachNotFound(t *testing.T) {
	store := &fakeStore{coachExists: false}
	h := &Handler{repo: store}

	req := requestWithCoachID(http.MethodPost, uuid.NewString(), createReviewRequest{
		Rating:  4,
		Comment: "great coach",
	})
	w := httptest.NewRecorder()

	h.createReview(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusNotFound, w.Body.String())
	}
	got := decodeError(t, w)
	if got.Code != "NOT_FOUND" {
		t.Errorf("code = %q, want NOT_FOUND", got.Code)
	}
	if store.saveCalled {
		t.Error("SaveReview should not be called when the coach doesn't exist")
	}
}

func TestCreateReview_MalformedCoachID(t *testing.T) {
	store := &fakeStore{coachExists: true}
	h := &Handler{repo: store}

	req := requestWithCoachID(http.MethodPost, "not-a-uuid", createReviewRequest{
		Rating:  4,
		Comment: "great coach",
	})
	w := httptest.NewRecorder()

	h.createReview(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusNotFound, w.Body.String())
	}
}

func TestListReviews_CoachNotFound(t *testing.T) {
	store := &fakeStore{coachExists: false}
	h := &Handler{repo: store}

	req := requestWithCoachID(http.MethodGet, uuid.NewString(), nil)
	w := httptest.NewRecorder()

	h.listReviews(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusNotFound, w.Body.String())
	}
	got := decodeError(t, w)
	if got.Code != "NOT_FOUND" {
		t.Errorf("code = %q, want NOT_FOUND", got.Code)
	}
}

func TestListReviews_MalformedCoachID(t *testing.T) {
	store := &fakeStore{coachExists: true}
	h := &Handler{repo: store}

	req := requestWithCoachID(http.MethodGet, "not-a-uuid", nil)
	w := httptest.NewRecorder()

	h.listReviews(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusNotFound, w.Body.String())
	}
}

func TestListReviews_Success(t *testing.T) {
	coachID := uuid.New()
	store := &fakeStore{
		coachExists: true,
		listRows: []sqlcgen.ListReviewsByCoachRow{
			{ID: uuid.New(), CoachUserID: coachID, CoacheeName: "Jane", Rating: 5, Comment: "great"},
		},
		total: 1,
	}
	h := &Handler{repo: store}

	req := requestWithCoachID(http.MethodGet, coachID.String(), nil)
	w := httptest.NewRecorder()

	h.listReviews(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", w.Code, http.StatusOK, w.Body.String())
	}
	var got listReviewsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.Total != 1 || len(got.Items) != 1 {
		t.Fatalf("got %+v, want 1 item / total 1", got)
	}
	if got.Items[0].CoacheeName != "Jane" || got.Items[0].Rating != 5 {
		t.Errorf("unexpected item: %+v", got.Items[0])
	}
}
