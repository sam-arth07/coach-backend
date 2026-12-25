// Package account deletes accounts. It knows the order of the steps. What to
// erase is up to the package that owns the data.
package account

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/db/sqlcgen"
	"coach-backend/internal/platform/storage"
)

// Eraser removes what one package stores about a person, inside the transaction
// that deletes the account. It runs a second time later, so it must accept that
// there is nothing left. What other people need to keep (their conversations,
// past sessions and ratings) stays, without the name.
type Eraser interface {
	EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error
}

// lateWrites is how long something that began before a deletion can still write
// afterwards. Upload links last longest.
const lateWrites = storage.PresignLifetime + 5*time.Minute

const outsideTimeout = 20 * time.Second

type Service struct {
	pool    *pgxpool.Pool
	q       *sqlcgen.Queries
	users   *auth.Repository
	photos  storage.Store
	erasers []Eraser
}

// NewService takes the erasers in the order they run in. The user's own row is
// always last, because the others still act as that user.
func NewService(pool *pgxpool.Pool, users *auth.Repository, photos storage.Store, erasers ...Eraser) *Service {
	return &Service{pool: pool, q: sqlcgen.New(pool), users: users, photos: photos, erasers: append(erasers, users)}
}

// Delete erases the account. When it returns nil, the account is gone for
// everyone. Clerk or the photo storage being down doesn't fail it: Sweep
// finishes that part later.
func (s *Service) Delete(ctx context.Context, u auth.User) error {
	if err := s.erase(ctx, u.ID, u.ClerkUserID); err != nil {
		return err
	}
	// Not cut short when the app hangs up.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), outsideTimeout)
	defer cancel()
	if err := s.eraseOutside(ctx, u.ID, u.ClerkUserID); err != nil {
		slog.WarnContext(ctx, "account deletion will be finished later", "user_id", u.ID, "error", err)
	}
	return nil
}

func (s *Service) erase(ctx context.Context, userID uuid.UUID, clerkUserID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback(ctx) // no-op once committed
	q := s.q.WithTx(tx)
	if err := q.LockDeletions(ctx); err != nil {
		return fmt.Errorf("lock deletions: %w", err)
	}
	if _, err := q.LockUserForDeletion(ctx, userID); err != nil {
		return fmt.Errorf("lock user: %w", err)
	}
	if err := q.InsertAccountDeletion(ctx, sqlcgen.InsertAccountDeletionParams{UserID: userID, ClerkUserID: clerkUserID}); err != nil {
		return fmt.Errorf("record deletion: %w", err)
	}
	for _, e := range s.erasers {
		if err := e.EraseUser(ctx, tx, userID); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

func (s *Service) eraseOutside(ctx context.Context, userID uuid.UUID, clerkUserID string) error {
	return errors.Join(s.users.DeleteIdentity(ctx, clerkUserID), s.photos.DeleteAll(ctx, userID))
}

// Sweep does every deletion of a while ago once more and then forgets it. That
// catches what Clerk or the storage refused the first time, and what a request
// or upload that was already under way wrote afterwards.
func (s *Service) Sweep(ctx context.Context) error {
	rows, err := s.q.ListAccountDeletions(ctx, pgtype.Timestamptz{Time: time.Now().Add(-lateWrites), Valid: true})
	if err != nil {
		return fmt.Errorf("list account deletions: %w", err)
	}
	var failed error
	for _, row := range rows {
		if err := s.finish(ctx, row); err != nil {
			failed = errors.Join(failed, fmt.Errorf("user %s: %w", row.UserID, err))
		}
	}
	return failed
}

func (s *Service) finish(ctx context.Context, row sqlcgen.AccountDeletion) error {
	ctx, cancel := context.WithTimeout(ctx, outsideTimeout)
	defer cancel()
	if err := s.erase(ctx, row.UserID, row.ClerkUserID); err != nil {
		return err
	}
	if err := s.eraseOutside(ctx, row.UserID, row.ClerkUserID); err != nil {
		return err
	}
	if err := s.q.DeleteAccountDeletion(ctx, row.UserID); err != nil {
		return fmt.Errorf("forget deletion: %w", err)
	}
	return nil
}

type Handler struct {
	service *Service
}

func NewHandler(service *Service) *Handler { return &Handler{service: service} }

func (h *Handler) RegisterRoutes(mux chi.Router) {
	mux.With(h.service.users.Middleware()).Delete("/me", h.deleteMe)
}

// deleteMe handles DELETE /me. The session it was called with stops working.
func (h *Handler) deleteMe(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.UserFromContext(r.Context())
	if !ok {
		apierror.Write(w, r, apierror.ErrUnauthorized)
		return
	}
	if err := h.service.Delete(r.Context(), u); err != nil {
		apierror.Write(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
