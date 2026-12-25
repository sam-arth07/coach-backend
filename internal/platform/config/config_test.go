package config

import "testing"

func TestBucketNeedsKeys(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://localhost/coach")
	t.Setenv("CLERK_SECRET_KEY", "test")
	t.Setenv("ADMIN_API_KEY", "test")
	t.Setenv("S3_BUCKET", "photos")
	t.Setenv("S3_ACCESS_KEY_ID", "")
	t.Setenv("S3_SECRET_ACCESS_KEY", "")
	if _, err := Load(); err == nil {
		t.Error("a bucket without keys must stop startup, or every upload fails later")
	}
	t.Setenv("S3_ACCESS_KEY_ID", "id")
	t.Setenv("S3_SECRET_ACCESS_KEY", "secret")
	if _, err := Load(); err != nil {
		t.Error(err)
	}
}
