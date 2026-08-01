package admin

import (
	"crypto/subtle"
	"net/http"

	"coach-backend/internal/platform/apierror"
)

// adminKeyHeader is the shared-secret header internal/admin's endpoints
// require. Deliberately not internal/auth's Clerk-backed middleware — see
// CLAUDE.md's identity model note: Clerk has no concept of "admin", there's
// no admin-role concept anywhere else in this system, and building a full
// RBAC system for one internal action (guide §9's manual verification flip)
// would be over-engineering for v1.
const adminKeyHeader = "X-Admin-Key"

// Middleware checks the X-Admin-Key header against the configured admin API
// key using a constant-time comparison, to avoid a timing side-channel on a
// secret comparison. 401s via apierror.ErrUnauthorized if the header is
// missing or wrong.
func Middleware(adminAPIKey string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(adminKeyHeader)
			if key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(adminAPIKey)) != 1 {
				apierror.Write(w, r, apierror.ErrUnauthorized)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
