package storage

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
)

const maxDiskUploadBytes = 10 << 20

// Disk is a Store in a local folder, so the app's photo screens work in
// development without a storage account. Not for hosted environments, whose
// disks are wiped on every deploy.
type Disk struct {
	root   *os.Root
	secret []byte
	now    func() time.Time
}

func NewDisk(dir string) (*Disk, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create media folder: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open media folder: %w", err)
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, fmt.Errorf("generate upload secret: %w", err)
	}
	return &Disk{root: root, secret: secret, now: time.Now}, nil
}

func (d *Disk) PresignUpload(_ context.Context, key Key, contentType string) (string, error) {
	expires := strconv.FormatInt(d.now().Add(PresignLifetime).Unix(), 10)
	query := url.Values{"expires": {expires}, "signature": {d.sign(key, contentType, expires)}}
	return "/" + string(key) + "?" + query.Encode(), nil
}

func (d *Disk) sign(key Key, contentType, expires string) string {
	mac := hmac.New(sha256.New, d.secret)
	mac.Write([]byte(string(key) + "\n" + contentType + "\n" + expires))
	return hex.EncodeToString(mac.Sum(nil))
}

// Receive answers a PUT to a URL from PresignUpload.
func (d *Disk) Receive(w http.ResponseWriter, r *http.Request, key Key) {
	expires := r.URL.Query().Get("expires")
	want := d.sign(key, r.Header.Get("Content-Type"), expires)
	deadline, err := strconv.ParseInt(expires, 10, 64)
	if err != nil || !hmac.Equal([]byte(want), []byte(r.URL.Query().Get("signature"))) || d.now().Unix() > deadline {
		apierror.Write(w, r, apierror.Forbidden("upload link is invalid or has expired"))
		return
	}

	// Read fully before writing, so a dropped connection never leaves half a photo.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxDiskUploadBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		apierror.Write(w, r, apierror.New(http.StatusRequestEntityTooLarge, "PHOTO_TOO_LARGE", "photo is too large"))
		return
	}
	if err != nil {
		apierror.Write(w, r, apierror.Validation("upload was interrupted"))
		return
	}
	if err := d.root.MkdirAll(path.Dir(string(key)), 0o750); err != nil {
		apierror.Write(w, r, fmt.Errorf("create photo folder: %w", err))
		return
	}
	if err := d.root.WriteFile(string(key), body, 0o600); err != nil {
		apierror.Write(w, r, fmt.Errorf("write photo: %w", err))
		return
	}
	w.WriteHeader(http.StatusOK)
}

func (d *Disk) Serve(w http.ResponseWriter, r *http.Request, key Key) {
	f, err := d.root.Open(string(key))
	if errors.Is(err, fs.ErrNotExist) {
		apierror.Write(w, r, apierror.NotFound("photo not found"))
		return
	}
	if err != nil {
		apierror.Write(w, r, fmt.Errorf("open photo: %w", err))
		return
	}
	defer func() { _ = f.Close() }()
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable") // a key's photo never changes
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, path.Base(string(key)), time.Time{}, f)
}

func (d *Disk) DeleteAll(_ context.Context, owner uuid.UUID) error {
	if err := d.root.RemoveAll(strings.TrimSuffix(ownerFolder(owner), "/")); err != nil {
		return fmt.Errorf("delete photos: %w", err)
	}
	return nil
}
