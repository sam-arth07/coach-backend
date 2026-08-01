package media

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/storage"
)

func TestValidateContentType(t *testing.T) {
	cases := []struct {
		name        string
		contentType string
		wantExt     string
		wantErr     bool
	}{
		{"jpeg allowed", "image/jpeg", ".jpg", false},
		{"png allowed", "image/png", ".png", false},
		{"webp allowed", "image/webp", ".webp", false},
		{"gif rejected", "image/gif", "", true},
		{"pdf rejected", "application/pdf", "", true},
		{"video rejected", "video/mp4", "", true},
		{"empty rejected", "", "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ext, err := validateContentType(tc.contentType)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error for contentType %q, got nil", tc.contentType)
				}
				var apiErr *apierror.Error
				if !errors.As(err, &apiErr) {
					t.Fatalf("expected *apierror.Error, got %T", err)
				}
				if apiErr.Status != 422 {
					t.Fatalf("expected 422 status, got %d", apiErr.Status)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if ext != tc.wantExt {
				t.Fatalf("expected ext %q, got %q", tc.wantExt, ext)
			}
		})
	}
}

func TestBuildKey(t *testing.T) {
	userID := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	uploadID := uuid.MustParse("22222222-2222-2222-2222-222222222222")

	got := buildKey(userID, uploadID, ".jpg")
	want := "media/11111111-1111-1111-1111-111111111111/22222222-2222-2222-2222-222222222222.jpg"
	if got != want {
		t.Fatalf("expected key %q, got %q", want, got)
	}
}

// TestServicePresign_InvalidContentTypeDoesNotTouchStorage proves validation
// short-circuits before the storage call: storage is nil here, so if Presign
// reached s.storage.PresignUpload before returning the validation error,
// this would panic on a nil pointer dereference instead of returning
// cleanly.
func TestServicePresign_InvalidContentTypeDoesNotTouchStorage(t *testing.T) {
	svc := &Service{storage: nil}

	_, _, err := svc.Presign(context.Background(), uuid.New(), "application/pdf")
	if err == nil {
		t.Fatal("expected error for disallowed content type")
	}
	var apiErr *apierror.Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *apierror.Error, got %T", err)
	}
	if apiErr.Status != 422 {
		t.Fatalf("expected 422 status, got %d", apiErr.Status)
	}
}

// TestServicePresign_Success exercises the real code path end to end
// without needing real S3 credentials or a reachable endpoint: presigning a
// PUT URL is a local signing computation (aws-sdk-go-v2 builds and signs
// the request but never dials the network to do it), so pointing the
// client at an endpoint with nothing listening is enough.
func TestServicePresign_Success(t *testing.T) {
	client := storage.New(storage.Config{
		Endpoint:        "http://127.0.0.1:1",
		Region:          "us-east-1",
		Bucket:          "test-bucket",
		AccessKeyID:     "test",
		SecretAccessKey: "test",
		ForcePathStyle:  true,
	})
	svc := NewService(client)

	userID := uuid.New()
	uploadURL, ref, err := svc.Presign(context.Background(), userID, "image/png")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if uploadURL == "" {
		t.Fatal("expected non-empty uploadURL")
	}
	if !strings.HasPrefix(uploadURL, "http://127.0.0.1:1/") {
		t.Fatalf("expected uploadURL to target the configured endpoint, got %q", uploadURL)
	}

	wantPrefix := "s3://test-bucket/media/" + userID.String() + "/"
	if !strings.HasPrefix(ref, wantPrefix) {
		t.Fatalf("expected ref to start with %q, got %q", wantPrefix, ref)
	}
	if !strings.HasSuffix(ref, ".png") {
		t.Fatalf("expected ref to end with .png, got %q", ref)
	}
}

// TestServicePresign_PublicBaseURL checks the "ref is the final CDN URL"
// path (guide §6) when S3_PUBLIC_BASE_URL is configured.
func TestServicePresign_PublicBaseURL(t *testing.T) {
	client := storage.New(storage.Config{
		Endpoint:        "http://127.0.0.1:1",
		Region:          "us-east-1",
		Bucket:          "test-bucket",
		AccessKeyID:     "test",
		SecretAccessKey: "test",
		ForcePathStyle:  true,
		PublicBaseURL:   "https://cdn.example.com",
	})
	svc := NewService(client)

	userID := uuid.New()
	_, ref, err := svc.Presign(context.Background(), userID, "image/jpeg")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	wantPrefix := "https://cdn.example.com/media/" + userID.String() + "/"
	if !strings.HasPrefix(ref, wantPrefix) {
		t.Fatalf("expected ref to start with %q, got %q", wantPrefix, ref)
	}
	if !strings.HasSuffix(ref, ".jpg") {
		t.Fatalf("expected ref to end with .jpg, got %q", ref)
	}
}
