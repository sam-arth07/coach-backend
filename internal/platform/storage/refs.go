package storage

import (
	"regexp"
	"strings"

	"github.com/google/uuid"

	"coach-backend/internal/platform/apierror"
)

// Key identifies one stored photo: media/{ownerID}/{photoID}.{ext}. It is what
// the database holds. Clients see a URL built from it (Refs.URL), so moving to
// another bucket or CDN needs no data change.
type Key string

const uuidPattern = `[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}`

var keyAtEnd = regexp.MustCompile(`(?:^|/)(media/` + uuidPattern + `/` + uuidPattern + `\.(?:jpg|png|webp))$`)

// NewKey returns a fresh key for a photo uploaded by owner. ext includes the dot.
func NewKey(owner uuid.UUID, ext string) Key {
	return Key(ownerFolder(owner) + uuid.New().String() + ext)
}

func ownerFolder(owner uuid.UUID) string { return "media/" + owner.String() + "/" }

// ParseKey finds the key in any form a ref has had: the key itself, a URL built
// from it, or the s3://bucket/key refs that early versions stored.
func ParseKey(ref string) (Key, bool) {
	ref, _, _ = strings.Cut(ref, "?")
	m := keyAtEnd.FindStringSubmatch(ref)
	if m == nil {
		return "", false
	}
	return Key(m[1]), true
}

func (k Key) ownedBy(owner uuid.UUID) bool {
	return strings.HasPrefix(string(k), ownerFolder(owner))
}

// Refs translates between the keys in the database and the photo refs clients
// send and receive.
type Refs struct {
	publicBaseURL string
}

// NewRefs takes the public address of the bucket or its CDN. When that is empty,
// photos are served by this API and refs are paths relative to it.
func NewRefs(publicBaseURL string) Refs {
	return Refs{publicBaseURL: strings.TrimRight(publicBaseURL, "/")}
}

// URL returns the ref to send to clients. ok is false when stored isn't one of
// our photos, which no client could load.
func (r Refs) URL(stored string) (url string, ok bool) {
	key, ok := ParseKey(stored)
	if !ok {
		return "", false
	}
	return r.publicBaseURL + "/" + string(key), true
}

// OptionalURL is URL for a nullable column.
func (r Refs) OptionalURL(stored *string) *string {
	if stored == nil {
		return nil
	}
	url, ok := r.URL(*stored)
	if !ok {
		return nil
	}
	return &url
}

// Claim returns what to store for a ref the caller sent. Only the caller's own
// uploads are accepted, so a profile can't point everyone who views it at an
// arbitrary address or at someone else's photo.
func (r Refs) Claim(owner uuid.UUID, ref string) (string, error) {
	key, ok := ParseKey(ref)
	if !ok || !key.ownedBy(owner) {
		return "", apierror.Validation("photo must be one you uploaded")
	}
	return string(key), nil
}

// ClaimOptional is Claim for a nullable field, where blank also means unset.
func (r Refs) ClaimOptional(owner uuid.UUID, ref *string) (*string, error) {
	if ref == nil || strings.TrimSpace(*ref) == "" {
		return nil, nil
	}
	key, err := r.Claim(owner, *ref)
	if err != nil {
		return nil, err
	}
	return &key, nil
}
