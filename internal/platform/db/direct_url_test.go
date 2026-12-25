package db

import "testing"

func TestDirectURL(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://u:p@ep-cool-1-pooler.ap-southeast-1.aws.neon.tech/db?sslmode=require": "postgres://u:p@ep-cool-1.ap-southeast-1.aws.neon.tech/db?sslmode=require",
		"postgres://u:p@ep-cool-1.ap-southeast-1.aws.neon.tech/db":                        "postgres://u:p@ep-cool-1.ap-southeast-1.aws.neon.tech/db",
		"postgres://u:p@my-pooler.example.com/db":                                         "postgres://u:p@my-pooler.example.com/db",
	} {
		if got := directURL(in); got != want {
			t.Errorf("directURL(%q) = %q, want %q", in, got, want)
		}
	}
}
