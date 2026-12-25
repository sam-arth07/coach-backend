package storage

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// fakeBucket answers the two calls DeleteAll makes, one key per page.
func fakeBucket(t *testing.T, keys *[]string) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			key := strings.TrimPrefix(r.URL.Path, "/photos/")
			*keys = slices.DeleteFunc(*keys, func(k string) bool { return k == key })
			w.WriteHeader(http.StatusNoContent)
			return
		}
		prefix, after := r.URL.Query().Get("prefix"), r.URL.Query().Get("continuation-token")
		var match []string
		for _, k := range *keys {
			if strings.HasPrefix(k, prefix) && k > after {
				match = append(match, k)
			}
		}
		w.Header().Set("Content-Type", "application/xml")
		contents, next := "", ""
		if len(match) > 0 {
			contents = "<Contents><Key>" + match[0] + "</Key></Contents>"
		}
		if len(match) > 1 {
			next = "<NextContinuationToken>" + match[0] + "</NextContinuationToken>"
		}
		_, _ = fmt.Fprintf(w, "<ListBucketResult><IsTruncated>%t</IsTruncated>%s%s</ListBucketResult>", len(match) > 1, next, contents)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestS3DeletesOnlyTheOwnersPhotos(t *testing.T) {
	owner, other := uuid.New(), NewKey(uuid.New(), ".jpg")
	keys := []string{string(NewKey(owner, ".jpg")), string(NewKey(owner, ".png")), string(NewKey(owner, ".webp")), string(other)}
	slices.Sort(keys)
	srv := fakeBucket(t, &keys)
	bucket := NewS3(S3Config{Endpoint: srv.URL, Region: "test", Bucket: "photos", AccessKeyID: "id", SecretAccessKey: "secret", ForcePathStyle: true})

	if err := bucket.DeleteAll(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(keys, []string{string(other)}) {
		t.Errorf("left = %v, want only %v", keys, other)
	}
	if err := bucket.DeleteAll(context.Background(), owner); err != nil {
		t.Errorf("deleting nothing: %v", err)
	}
}
