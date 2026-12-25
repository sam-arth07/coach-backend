package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/clerk/clerk-sdk-go/v2"
	clerkhttp "github.com/clerk/clerk-sdk-go/v2/http"
	clerkuser "github.com/clerk/clerk-sdk-go/v2/user"
	"github.com/jackc/pgx/v5"

	"coach-backend/internal/platform/apierror"
)

type contextKey int

const userContextKey contextKey = iota

// Middleware verifies the Clerk session token on the Authorization header,
// then lazily syncs the caller into our local users table (keyed by
// clerk_user_id) and attaches the resulting User to the request context.
// Every other domain package that needs an authenticated caller chains this
// in front of its routes and reads auth.UserFromContext — nobody else talks
// to Clerk or the users table directly.
//
// Deliberately uses WithHeaderAuthorization, not RequireHeaderAuthorization:
// the latter has its own hardcoded 403-with-empty-body response for "no
// Authorization header at all" that bypasses AuthorizationFailureHandler
// entirely, breaking the {code,message} error contract (guide §8) for
// exactly the "no session" case every protected route needs to get right.
// WithHeaderAuthorization defers that case to syncUser's own nil-claims
// check below, which already returns a proper 401 apierror.
func (repo *Repository) Middleware() func(http.Handler) http.Handler {
	withSession := clerkhttp.WithHeaderAuthorization(
		clerkhttp.AuthorizationFailureHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apierror.Write(w, r, apierror.ErrUnauthorized)
		})),
	)

	return func(next http.Handler) http.Handler {
		return withSession(repo.syncUser(next))
	}
}

// errAccountDeleted has a code of its own, so an app that lost the answer to its
// deletion can tell from trying again that it worked.
var errAccountDeleted = apierror.New(http.StatusUnauthorized, "ACCOUNT_DELETED", "this account was deleted")

func (repo *Repository) syncUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claims, ok := clerk.SessionClaimsFromContext(r.Context())
		if !ok || claims == nil {
			apierror.Write(w, r, apierror.ErrUnauthorized)
			return
		}

		u, err := repo.GetByClerkID(r.Context(), claims.Subject)
		if errors.Is(err, pgx.ErrNoRows) {
			u, err = repo.provisionFromClerk(r.Context(), claims.Subject)
		}
		if err != nil {
			apierror.Write(w, r, err)
			return
		}

		ctx := context.WithValue(r.Context(), userContextKey, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (repo *Repository) provisionFromClerk(ctx context.Context, clerkUserID string) (User, error) {
	// A session stays valid for a moment after its account was deleted. It must
	// not bring the account back.
	deleting, err := repo.q.IsAccountBeingDeleted(ctx, clerkUserID)
	if err != nil {
		return User{}, fmt.Errorf("is account being deleted: %w", err)
	}
	if deleting {
		return User{}, errAccountDeleted
	}

	cu, err := clerkuser.Get(ctx, clerkUserID)
	if err != nil {
		return User{}, apierror.ErrUnauthorized
	}

	phone := primaryPhoneNumber(cu)
	if phone == "" {
		return User{}, apierror.Validation("account has no verified phone number")
	}

	return repo.SyncUser(ctx, clerkUserID, phone)
}

func primaryPhoneNumber(u *clerk.User) string {
	if u.PrimaryPhoneNumberID == nil {
		return ""
	}
	for _, p := range u.PhoneNumbers {
		if p.ID == *u.PrimaryPhoneNumberID {
			return p.PhoneNumber
		}
	}
	return ""
}

// UserFromContext reads the User attached by Middleware. Only ever called
// downstream of Middleware, so the bool is really just a defensive check.
func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userContextKey).(User)
	return u, ok
}
