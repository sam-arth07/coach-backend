// Package media implements the presigned-upload flow described in
// docs/backend-implementation-guide.md §6: the client asks this API for a
// short-lived presigned PUT URL, uploads bytes directly to object storage,
// and the ref handed back is immediately usable — no separate "confirm"
// round-trip, because the ref *is* the final CDN URL (see storage.Client.RefFor).
//
// There is no `media` table and no other domain-specific state here: the ref
// this package returns is opaque and other domains (coach, coachee, ...)
// store it in their own columns (Coach.photoUrl, CoachProfile.photoRef,
// etc). This package does not know or care who ends up holding the ref.
package media

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/storage"
)

// contentTypeExtensions is the allowlist of accepted upload content types.
// This endpoint backs marketplace profile-photo uploads, not a general file
// store — arbitrary content types (video, pdf, executables, ...) are
// rejected outright rather than passed through to storage.
var contentTypeExtensions = map[string]string{
	"image/jpeg": ".jpg",
	"image/png":  ".png",
	"image/webp": ".webp",
}

// Service holds the presign business logic: content-type validation and
// storage-key generation, then delegates the actual presigning to the S3
// client. Kept separate from Handler so it's testable without an HTTP
// request/response pair.
type Service struct {
	storage *storage.Client
}

func NewService(storageClient *storage.Client) *Service {
	return &Service{storage: storageClient}
}

// validateContentType checks contentType against the allowlist and returns
// the file extension to use for the storage key. Pure function, no I/O —
// unit tested directly without needing a storage client at all.
func validateContentType(contentType string) (ext string, err error) {
	ext, ok := contentTypeExtensions[contentType]
	if !ok {
		return "", apierror.Validation("contentType must be one of image/jpeg, image/png, image/webp")
	}
	return ext, nil
}

// buildKey generates the storage key for a new upload:
// media/{userID}/{uploadID}{ext}. Pure function, no I/O.
func buildKey(userID, uploadID uuid.UUID, ext string) string {
	return fmt.Sprintf("media/%s/%s%s", userID, uploadID, ext)
}

// Presign validates contentType, generates a fresh storage key scoped to
// userID, and asks the storage client for a presigned PUT URL. The returned
// ref is the final, permanent reference the caller (or whichever domain the
// caller is about to hand it to, e.g. Coach.photoUrl) stores — there is no
// separate confirm step, per guide §6's recommended "ref is the final CDN
// URL" pattern.
//
// This package intentionally does not expose a GET /media/{ref} endpoint.
// The guide's recommended pattern serves refs as direct public URLs (bucket
// configured with S3_PUBLIC_BASE_URL, or a CDN in front of it), so the
// client fetches the ref directly and never calls back into this API to
// read media. If the bucket ever needs to be private, storage.Client
// already has PresignDownload for that case and a GET fallback endpoint
// could be added then — not needed for the guide's recommended pattern, so
// it's not built now.
func (s *Service) Presign(ctx context.Context, userID uuid.UUID, contentType string) (uploadURL, ref string, err error) {
	ext, err := validateContentType(contentType)
	if err != nil {
		return "", "", err
	}

	key := buildKey(userID, uuid.New(), ext)

	uploadURL, ref, err = s.storage.PresignUpload(ctx, key, contentType)
	if err != nil {
		return "", "", fmt.Errorf("presign upload: %w", err)
	}
	return uploadURL, ref, nil
}
