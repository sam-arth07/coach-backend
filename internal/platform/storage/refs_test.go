package storage

import (
	"testing"

	"github.com/google/uuid"
)

func TestRefs(t *testing.T) {
	owner := uuid.New()
	key := string(NewKey(owner, ".jpg"))
	cdn := NewRefs("https://cdn.example.com/")

	// Every form a ref has had is stored as the same key.
	for _, ref := range []string{key, "/" + key, "s3://coach-media-dev/" + key, "https://old.example.com/" + key + "?X-Amz-Signature=abc"} {
		got, err := cdn.Claim(owner, ref)
		if err != nil || got != key {
			t.Errorf("Claim(%q) = %q, %v; want %q", ref, got, err, key)
		}
		if url, ok := cdn.URL(ref); !ok || url != "https://cdn.example.com/"+key {
			t.Errorf("URL(%q) = %q, %v", ref, url, ok)
		}
	}
	if url, _ := NewRefs("").URL(key); url != "/"+key {
		t.Errorf("URL without a public address = %q", url)
	}

	for _, ref := range []string{
		"", "https://example.com/tracker.gif", "media/../../etc/passwd",
		"media/" + owner.String() + "/x.jpg", key + ".html", "x" + key,
		string(NewKey(uuid.New(), ".jpg")), // someone else's
	} {
		if got, err := cdn.Claim(owner, ref); err == nil {
			t.Errorf("Claim(%q) = %q, want an error", ref, got)
		}
	}
	blank := " "
	for _, unset := range []*string{nil, new(string), &blank} {
		if got, err := cdn.ClaimOptional(owner, unset); got != nil || err != nil {
			t.Errorf("ClaimOptional(unset) = %v, %v", got, err)
		}
	}
	if cdn.OptionalURL(nil) != nil {
		t.Error("OptionalURL(nil) != nil")
	}
}
