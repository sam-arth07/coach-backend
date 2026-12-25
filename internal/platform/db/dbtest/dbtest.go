// Package dbtest gives tests a real, migrated Postgres database. Each call
// gets its own database, so tests can run in parallel (within and across
// packages) and never touch the data in anyone's development database.
package dbtest

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EnvVar holds the connection string of a Postgres server on which the tests
// may create and drop databases. Deliberately not DATABASE_URL, which could be
// pointing at a hosted environment.
const EnvVar = "TEST_DATABASE_URL"

// New returns a pool on a fresh database with every migration applied. The
// database is dropped when the test ends. Skips the test when EnvVar is unset,
// except in CI, where a silent skip would hide that nothing was tested.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	pool := NewEmpty(t)
	for _, name := range Migrations(t) {
		Apply(t, pool, name+".up.sql")
	}
	return pool
}

// NewEmpty is New without the migrations, for testing a migration itself.
func NewEmpty(t testing.TB) *pgxpool.Pool {
	t.Helper()
	serverURL := os.Getenv(EnvVar)
	if serverURL == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s must be set in CI", EnvVar)
		}
		t.Skipf("%s is not set, skipping database test (see README, \"Running tests\")", EnvVar)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	name := "coach_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec := func(ctx context.Context, sql string) error {
		conn, err := pgx.Connect(ctx, serverURL)
		if err != nil {
			return err
		}
		defer conn.Close(ctx)
		_, err = conn.Exec(ctx, sql)
		return err
	}
	if err := exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
	})

	cfg, err := pgxpool.ParseConfig(serverURL)
	if err != nil {
		t.Fatalf("parse %s: %v", EnvVar, err)
	}
	cfg.ConnConfig.Database = name
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect to test database: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// URL is the connection string of the database behind a pool from New or NewEmpty.
func URL(t testing.TB, pool *pgxpool.Pool) string {
	t.Helper()
	u, err := url.Parse(os.Getenv(EnvVar))
	if err != nil {
		t.Fatalf("parse %s: %v", EnvVar, err)
	}
	u.Path = "/" + pool.Config().ConnConfig.Database
	return u.String()
}

func migrationsDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "db", "migrations")
}

// Migrations lists migration names in order, without the .up.sql suffix.
func Migrations(t testing.TB) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(migrationsDir(), "*.up.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found in %s (err: %v)", migrationsDir(), err)
	}
	sort.Strings(files)
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = strings.TrimSuffix(filepath.Base(f), ".up.sql")
	}
	return names
}

// Apply runs one migration file.
func Apply(t testing.TB, pool *pgxpool.Pool, file string) {
	t.Helper()
	sql, err := os.ReadFile(filepath.Join(migrationsDir(), file))
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	if _, err := pool.Exec(context.Background(), string(sql)); err != nil {
		t.Fatalf("apply %s: %v", file, err)
	}
}
