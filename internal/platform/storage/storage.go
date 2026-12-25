// Package storage keeps uploaded photos in an S3-compatible bucket or, for
// local development, in a folder on disk. See
// docs/backend-implementation-guide.md §6.
package storage

import (
	"context"
	"net/http"
	"time"

	"coach-backend/internal/platform/apierror"
)

const presignLifetime = 10 * time.Minute

// Store is where photo bytes live. Keys come from NewKey or ParseKey.
type Store interface {
	// PresignUpload returns a short-lived URL that accepts one PUT of
	// contentType. A URL starting with "/" is relative to this API.
	PresignUpload(ctx context.Context, key Key, contentType string) (string, error)
	// Serve answers GET /media/{owner}/{file}.
	Serve(w http.ResponseWriter, r *http.Request, key Key)
}

var errUnavailable = apierror.New(http.StatusServiceUnavailable, "PHOTO_STORAGE_UNAVAILABLE",
	"Photos can't be uploaded right now. Please try again later.")

// Unavailable is the Store of a hosted environment with no bucket set up. The
// rest of the API works; only photo uploads are refused.
type Unavailable struct{}

func (Unavailable) PresignUpload(context.Context, Key, string) (string, error) {
	return "", errUnavailable
}

func (Unavailable) Serve(w http.ResponseWriter, r *http.Request, _ Key) {
	apierror.Write(w, r, apierror.NotFound("photo not found"))
}
