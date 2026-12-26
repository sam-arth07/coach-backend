// Package media implements the presigned-upload flow described in
// docs/backend-implementation-guide.md §6: the client asks for a short-lived
// upload URL, PUTs the photo there, and puts the ref it was given on a profile or in a message.
// There is no separate "confirm" call.
//
// There is no `media` table and no other state here. The domains that
// show photos (coach, coachee, messaging) store the photo's key in their own columns, and
// storage.Refs turns it into the address clients load it from.
package media

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/storage"
)

// contentTypeExtensions is the allowlist of accepted upload content types.
// This endpoint backs profile and chat photos, not a general file
// store — arbitrary content types (video, pdf, executables, ...) are
// rejected outright rather than passed through to storage.
var contentTypeExtensions = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

// Service holds the presign business logic, separate from Handler so it's
// testable without an HTTP request/response pair.
type Service struct {
	store storage.Store
	refs  storage.Refs
}

func NewService(store storage.Store, refs storage.Refs) *Service {
	return &Service{store: store, refs: refs}
}

// Presign returns a URL to upload one photo to, and the ref to store on a
// profile afterwards.
func (s *Service) Presign(ctx context.Context, userID uuid.UUID, contentType string) (uploadURL, ref string, err error) {
	ext, ok := contentTypeExtensions[contentType]
	if !ok {
		return "", "", apierror.Validation("contentType must be one of image/jpeg, image/png, image/webp")
	}
	key := storage.NewKey(userID, ext)
	uploadURL, err = s.store.PresignUpload(ctx, key, contentType)
	if err != nil {
		return "", "", fmt.Errorf("presign upload: %w", err)
	}
	ref, _ = s.refs.URL(string(key))
	return uploadURL, ref, nil
}
