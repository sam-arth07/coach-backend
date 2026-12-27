// Package apitest drives the real router over HTTP against a real Postgres,
// with real (locally signed) Clerk session tokens. It covers the flows that
// cross domain packages, which per-package tests with fakes cannot see.
package apitest

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/account"
	"coach-backend/internal/auth"
	"coach-backend/internal/booking"
	"coach-backend/internal/coach"
	"coach-backend/internal/coachee"
	"coach-backend/internal/interest"
	"coach-backend/internal/learner"
	"coach-backend/internal/media"
	"coach-backend/internal/messaging"
	"coach-backend/internal/notification"
	"coach-backend/internal/platform/db/dbtest"
	"coach-backend/internal/platform/httpserver"
	"coach-backend/internal/platform/storage"
	"coach-backend/internal/practice"
	"coach-backend/internal/review"
	"coach-backend/push"
)

const signingKeyID = "test-key"

var signingKey *rsa.PrivateKey

// TestMain points the Clerk SDK at a local JWKS endpoint, so the production
// auth middleware runs unmodified.
func TestMain(m *testing.M) {
	var err error
	if signingKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
		log.Fatal(err)
	}
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id, isUser := strings.CutPrefix(r.URL.Path, "/users/"); isUser {
			clerkUsers.serve(w, r, id)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": signingKeyID,
			"n": b64(signingKey.N.Bytes()), "e": b64(big.NewInt(int64(signingKey.E)).Bytes()),
		}}})
	}))
	clerk.SetBackend(clerk.NewBackend(&clerk.BackendConfig{URL: &jwks.URL, Key: clerk.String("sk_test_local")}))

	code := m.Run()
	jwks.Close()
	os.Exit(code)
}

// clerkUsers stands in for Clerk's /users/{id}: every user exists until deleted.
var clerkUsers fakeClerkUsers

type fakeClerkUsers struct {
	deleted sync.Map // id -> true
	down    sync.Map // id -> true makes deleting that user fail
}

func (f *fakeClerkUsers) serve(w http.ResponseWriter, r *http.Request, id string) {
	w.Header().Set("Content-Type", "application/json")
	_, gone := f.deleted.Load(id)
	_, down := f.down.Load(id)
	switch {
	case down:
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"errors":[]}`))
	case gone:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[{"code":"resource_not_found"}]}`))
	case r.Method == http.MethodDelete:
		f.deleted.Store(id, true)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": id, "deleted": true})
	default:
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": id, "primary_phone_number_id": "p1",
			"phone_numbers": []map[string]string{{"id": "p1", "phone_number": "+91" + id}},
		})
	}
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func sessionToken(t *testing.T, clerkUserID string) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": signingKeyID})
	now := time.Now()
	claims, _ := json.Marshal(map[string]any{
		"iss": "https://clerk.test", "sub": clerkUserID, "sid": "sess_test",
		"iat": now.Add(-time.Minute).Unix(), "nbf": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	unsigned := b64(header) + "." + b64(claims)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, signingKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return unsigned + "." + b64(sig)
}

type api struct {
	t       *testing.T
	pool    *pgxpool.Pool
	push    *push.Service
	pushes  pushRecorder
	handler http.Handler
	// accounts is for what runs on a schedule and not over HTTP.
	accounts  *account.Service
	reminders *booking.Reminders
	alerts    *booking.Alerts
}

func newAPI(t *testing.T) *api {
	t.Helper()
	t.Parallel()
	pool := dbtest.New(t)
	authRepo := auth.NewRepository(pool)
	pushes := make(pushRecorder, 100)
	pushService := push.New(pool, pushes, slog.Default())
	notifier := notification.NewNotifier(pushService)
	messagingRepo := messaging.NewRepository(pool, notifier)
	photos, err := storage.NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	photoRefs := storage.NewRefs("")
	coachRepo := coach.NewRepository(pool, photoRefs)
	coacheeRepo := coachee.NewRepository(pool)
	interestRepo := interest.NewRepository(pool, messagingRepo)
	reviewRepo := review.NewRepository(pool, notifier)
	learnerRepo := learner.NewRepository(pool)
	practiceRepo := practice.NewRepository(pool, notifier)
	bookingRepo := booking.NewRepository(pool, messagingRepo, coachRepo, notifier)
	accounts := account.NewService(pool, authRepo, photos, messagingRepo, bookingRepo, interestRepo, reviewRepo, coachRepo, coacheeRepo, learnerRepo, practiceRepo, notifier)
	return &api{t: t, pool: pool, push: pushService, pushes: pushes, accounts: accounts, reminders: booking.NewReminders(pool, notifier), alerts: booking.NewAlerts(bookingRepo, notifier), handler: httpserver.NewRouter(httpserver.Options{DB: pool},
		auth.NewHandler(authRepo, coachRepo, coacheeRepo),
		account.NewHandler(accounts),
		coach.NewHandler(coachRepo, authRepo, coach.WithCalendar(bookingRepo)),
		coachee.NewHandler(coacheeRepo, authRepo, photoRefs),
		media.NewHandler(photos, photoRefs, authRepo),
		interest.NewHandler(interestRepo, authRepo),
		review.NewHandler(reviewRepo, authRepo),
		messaging.NewHandler(messagingRepo, authRepo, photoRefs, bookingRepo),
		booking.NewHandler(bookingRepo, authRepo, photoRefs),
		learner.NewHandler(learnerRepo, authRepo, photoRefs),
		practice.NewHandler(practiceRepo, authRepo),
		notification.NewHandler(pushService, authRepo),
	)}
}

type sentPush struct {
	device string
	push.Message
}

type pushRecorder chan sentPush

func (p pushRecorder) Send(_ context.Context, deviceID string, m push.Message, _ time.Duration) error {
	p <- sentPush{deviceID, m}
	return nil
}

// sentPushes sends what is queued and returns the notifications in it.
func (a *api) sentPushes() []sentPush {
	a.t.Helper()
	return slices.DeleteFunc(a.allPushes(), func(p sentPush) bool { return p.Title == "" })
}

// allPushes is sentPushes along with those that show nothing.
func (a *api) allPushes() []sentPush {
	a.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	a.push.Run(ctx)
	var sent []sentPush
	for len(a.pushes) > 0 {
		sent = append(sent, <-a.pushes)
	}
	return sent
}

// user is a signed-in caller. A nil *user makes an anonymous request.
type user struct {
	id      uuid.UUID
	clerkID string
	token   string
}

type obj = map[string]any

func (a *api) newUser(roles ...string) *user {
	a.t.Helper()
	clerkID := "user_" + uuid.NewString()
	var id uuid.UUID
	if err := a.pool.QueryRow(context.Background(),
		`INSERT INTO users (clerk_user_id, phone_number) VALUES ($1, $1) RETURNING id`, clerkID).Scan(&id); err != nil {
		a.t.Fatal(err)
	}
	u := &user{id: id, clerkID: clerkID, token: sessionToken(a.t, clerkID)}
	for _, role := range roles {
		a.do(u, "POST", "/me/role", obj{"role": role}, http.StatusOK, nil)
	}
	return u
}

func (a *api) newLearner(name string) *user {
	a.t.Helper()
	u := a.newUser("COACHEE")
	a.do(u, "PUT", "/me/coachee-profile", obj{"name": name, "location": "Gurugram"}, http.StatusOK, nil)
	return u
}

// profileBody is what the app's PUT /me/coach-profile sends for a filled-in form.
func profileBody() obj {
	return obj{
		"name": "Asha", "photoDone": true, "photoRef": nil, "galleryRefs": []string{},
		"bio": "Guitar teacher", "categoryIds": []string{"music"}, "subcategory": "Guitar",
		"deliveryMode": "BOTH", "location": "Sector 57, Gurugram",
		"experienceYears": 5, "pricePerSession": 800, "availabilitySet": true,
		"packages": []any{}, "sessionDays": []string{"MONDAY"},
		"audienceTypes": []string{"ADULTS"}, "batchTypes": []string{"ONE_ON_ONE"},
		"certifications": []any{}, "verificationStatus": "NONE",
	}
}

func (a *api) newCoach(extraRoles ...string) *user {
	a.t.Helper()
	u := a.newUser(append([]string{"COACH"}, extraRoles...)...)
	a.do(u, "PUT", "/me/coach-profile", profileBody(), http.StatusOK, nil)
	return u
}

func (a *api) request(u *user, method, path string, body any) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	if u != nil {
		req.Header.Set("Authorization", "Bearer "+u.token)
	}
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, req)
	return w
}

// do makes a request, requires wantStatus, and decodes the response into out.
func (a *api) do(u *user, method, path string, body any, wantStatus int, out any) {
	a.t.Helper()
	w := a.request(u, method, path, body)
	if w.Code != wantStatus {
		a.t.Fatalf("%s %s: status = %d, want %d; body = %s", method, path, w.Code, wantStatus, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			a.t.Fatalf("%s %s: decode %s: %v", method, path, w.Body, err)
		}
	}
}

type page[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
}

func (a *api) threads(u *user, as string) []messaging.QueryThread {
	a.t.Helper()
	var p page[messaging.QueryThread]
	a.do(u, "GET", "/me/threads?as="+as, nil, http.StatusOK, &p)
	return p.Items
}

func (a *api) messages(u *user, threadID string) []string {
	a.t.Helper()
	var msgs []messaging.QueryMessage
	a.do(u, "GET", "/threads/"+threadID+"/messages", nil, http.StatusOK, &msgs)
	texts := make([]string, len(msgs))
	for i, m := range msgs {
		texts[i] = m.Text
	}
	return texts
}

func (a *api) reviews(coach *user) []review.Review {
	a.t.Helper()
	var p page[review.Review]
	a.do(nil, "GET", fmt.Sprintf("/coaches/%s/reviews", coach.id), nil, http.StatusOK, &p)
	if p.Total != len(p.Items) {
		a.t.Fatalf("reviews total = %d, but %d items", p.Total, len(p.Items))
	}
	return p.Items
}

func (a *api) count(table string) int {
	a.t.Helper()
	var n int
	if err := a.pool.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		a.t.Fatal(err)
	}
	return n
}

func interestBody(coach *user, message string) obj {
	return obj{"coachId": coach.id, "coachName": "Asha", "serviceName": "Guitar", "message": message, "consentGiven": true}
}
