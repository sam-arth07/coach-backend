package media

import (
	"encoding/json"
	"strings"
	"testing"
)

// The full HTTP handler (h.presign) reads the caller off
// auth.UserFromContext, which is only ever populated by
// auth.Repository.Middleware() after a real Clerk session verification —
// there's no exported seam to fake that context value from outside the
// auth package (and auth itself has no tests exercising it either, so
// there's no established pattern to piggyback on here). Rather than stand
// up a real Clerk session, these tests pin down the two things that are
// actually specific to this handler and don't require auth: the JSON
// contract, and (in service_test.go) the presign logic the handler
// delegates to.

func TestPresignRequestJSONShape(t *testing.T) {
	var req presignRequest
	if err := json.Unmarshal([]byte(`{"contentType":"image/jpeg"}`), &req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if req.ContentType != "image/jpeg" {
		t.Fatalf("expected contentType image/jpeg, got %q", req.ContentType)
	}
}

func TestPresignResponseJSONShape(t *testing.T) {
	body, err := json.Marshal(presignResponse{
		UploadURL: "https://example.com/put?X-Amz-Signature=abc",
		Ref:       "https://cdn.example.com/media/user-1/upload-1.jpg",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := string(body)
	if !strings.Contains(got, `"uploadUrl":"https://example.com/put?X-Amz-Signature=abc"`) {
		t.Fatalf("expected uploadUrl field in response JSON, got %s", got)
	}
	if !strings.Contains(got, `"ref":"https://cdn.example.com/media/user-1/upload-1.jpg"`) {
		t.Fatalf("expected ref field in response JSON, got %s", got)
	}
}
