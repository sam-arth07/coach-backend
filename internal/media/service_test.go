package media

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
	"coach-backend/internal/platform/storage"
)

func TestPresignContentTypes(t *testing.T) {
	// Presigning is a local computation, so nothing has to listen here.
	store := storage.NewS3(storage.S3Config{
		Endpoint: "http://127.0.0.1:1", Region: "us-east-1", Bucket: "test-bucket",
		AccessKeyID: "test", SecretAccessKey: "test", ForcePathStyle: true,
	})
	svc := NewService(store, storage.NewRefs("https://cdn.example.com"))
	userID := uuid.New()

	for contentType, ext := range map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp"} {
		uploadURL, ref, err := svc.Presign(context.Background(), userID, contentType)
		if err != nil {
			t.Fatalf("%s: %v", contentType, err)
		}
		key := strings.TrimPrefix(ref, "https://cdn.example.com/")
		if !strings.HasPrefix(key, "media/"+userID.String()+"/") || !strings.HasSuffix(key, ext) {
			t.Errorf("%s: ref = %q", contentType, ref)
		}
		if !strings.HasPrefix(uploadURL, "http://127.0.0.1:1/test-bucket/"+key+"?") {
			t.Errorf("%s: uploadURL = %q, want it to store %q", contentType, uploadURL, key)
		}
	}

	for _, contentType := range []string{"image/gif", "application/pdf", "video/mp4", ""} {
		_, _, err := svc.Presign(context.Background(), userID, contentType)
		wantStatus(t, err, http.StatusUnprocessableEntity)
	}
}

func TestPresignWithoutStorage(t *testing.T) {
	_, _, err := NewService(storage.Unavailable{}, storage.NewRefs("")).Presign(context.Background(), uuid.New(), "image/jpeg")
	wantStatus(t, err, http.StatusServiceUnavailable)
}

func wantStatus(t *testing.T, err error, status int) {
	t.Helper()
	var apiErr *apierror.Error
	if !errors.As(err, &apiErr) || apiErr.Status != status {
		t.Errorf("err = %v, want status %d", err, status)
	}
}
