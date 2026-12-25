package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/clerk/clerk-sdk-go/v2"
	clerkuser "github.com/clerk/clerk-sdk-go/v2/user"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"coach-backend/internal/platform/db/sqlcgen"
)

// User is the identity every other domain package depends on: our internal
// id (used as the FK everywhere), the Clerk id, phone number, and roles.
type User struct {
	ID          uuid.UUID
	ClerkUserID string
	PhoneNumber string
	Roles       []string
}

func HasRole(u User, role string) bool {
	for _, r := range u.Roles {
		if r == role {
			return true
		}
	}
	return false
}

type Repository struct {
	q *sqlcgen.Queries
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{q: sqlcgen.New(pool)}
}

// GetByClerkID looks up an already-synced user. Returns pgx.ErrNoRows
// (wrapped) if this Clerk identity hasn't been seen before — the caller
// (RequireAuth) treats that as "first sight, go provision."
func (r *Repository) GetByClerkID(ctx context.Context, clerkUserID string) (User, error) {
	row, err := r.q.GetUserByClerkID(ctx, clerkUserID)
	if err != nil {
		return User{}, err
	}
	roles, err := r.q.GetUserRoles(ctx, row.ID)
	if err != nil {
		return User{}, fmt.Errorf("get user roles: %w", err)
	}
	return User{ID: row.ID, ClerkUserID: row.ClerkUserID, PhoneNumber: row.PhoneNumber, Roles: roles}, nil
}

// SyncUser upserts a user row for a Clerk identity. Only called on first
// sight of a clerk_user_id (see RequireAuth) — every other request is a
// plain read via GetByClerkID.
func (r *Repository) SyncUser(ctx context.Context, clerkUserID, phoneNumber string) (User, error) {
	row, err := r.q.UpsertUserByClerkID(ctx, sqlcgen.UpsertUserByClerkIDParams{
		ClerkUserID: clerkUserID,
		PhoneNumber: phoneNumber,
	})
	if err != nil {
		return User{}, fmt.Errorf("upsert user: %w", err)
	}
	roles, err := r.q.GetUserRoles(ctx, row.ID)
	if err != nil {
		return User{}, fmt.Errorf("get user roles: %w", err)
	}
	return User{ID: row.ID, ClerkUserID: row.ClerkUserID, PhoneNumber: row.PhoneNumber, Roles: roles}, nil
}

func (r *Repository) AddRole(ctx context.Context, userID uuid.UUID, role string) error {
	if err := r.q.AddUserRole(ctx, sqlcgen.AddUserRoleParams{UserID: userID, Role: role}); err != nil {
		return fmt.Errorf("add role: %w", err)
	}
	return nil
}

// EraseUser removes the phone number, Clerk id and roles. The row itself stays,
// see migration 17. Part of deleting an account.
func (r *Repository) EraseUser(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	q := r.q.WithTx(tx)
	if err := errors.Join(q.EraseUserIdentity(ctx, userID), q.DeleteUserRoles(ctx, userID)); err != nil {
		return fmt.Errorf("erase user: %w", err)
	}
	return nil
}

// DeleteIdentity deletes the person at Clerk, which ends their sessions on every
// phone. Someone already deleted there counts as success.
func (r *Repository) DeleteIdentity(ctx context.Context, clerkUserID string) error {
	_, err := clerkuser.Delete(ctx, clerkUserID)
	var apiErr *clerk.APIErrorResponse
	if errors.As(err, &apiErr) && apiErr.HTTPStatusCode == http.StatusNotFound {
		return nil
	}
	if err != nil {
		return fmt.Errorf("delete clerk user: %w", err)
	}
	return nil
}
