package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDiskUploadLinkExpires(t *testing.T) {
	disk, err := NewDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := NewKey(uuid.New(), ".jpg")
	link, _ := disk.PresignUpload(context.Background(), key, "image/jpeg")
	upload := func() int {
		req := httptest.NewRequest("PUT", link, strings.NewReader("photo"))
		req.Header.Set("Content-Type", "image/jpeg")
		w := httptest.NewRecorder()
		disk.Receive(w, req, key)
		return w.Code
	}

	if code := upload(); code != http.StatusOK {
		t.Fatalf("fresh link: status = %d", code)
	}
	disk.now = func() time.Time { return time.Now().Add(presignLifetime + time.Minute) }
	if code := upload(); code != http.StatusForbidden {
		t.Fatalf("expired link: status = %d, want 403", code)
	}
}
