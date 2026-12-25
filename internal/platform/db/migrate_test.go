package db_test

import (
	"context"
	"io/fs"
	"log/slog"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5/pgxpool"

	schema "coach-backend/db"
	"coach-backend/internal/platform/db"
	"coach-backend/internal/platform/db/dbtest"
)

func migrations(t *testing.T) fs.FS {
	t.Helper()
	files, err := fs.Sub(schema.Migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func version(t *testing.T, pool *pgxpool.Pool) (v int, dirty bool) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), "SELECT version, dirty FROM schema_migrations").Scan(&v, &dirty); err != nil {
		t.Fatal(err)
	}
	return v, dirty
}

func TestMigrateFromEmptyWithTwoInstancesStarting(t *testing.T) {
	pool := dbtest.NewEmpty(t)
	url := dbtest.URL(t, pool)

	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if err := db.Migrate(url, migrations(t), slog.New(slog.DiscardHandler)); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()

	if v, dirty := version(t, pool); v != len(dbtest.Migrations(t)) || dirty {
		t.Errorf("version, dirty = %d, %v, want %d, false", v, dirty, len(dbtest.Migrations(t)))
	}
}

func TestMigrateLeavesNewerDatabaseAlone(t *testing.T) {
	pool := dbtest.NewEmpty(t)
	url := dbtest.URL(t, pool)
	log := slog.New(slog.DiscardHandler)
	if err := db.Migrate(url, migrations(t), log); err != nil {
		t.Fatal(err)
	}

	older := fstest.MapFS{"000001_first.up.sql": {Data: []byte("CREATE TABLE must_not_run ()")}}
	if err := db.Migrate(url, older, log); err != nil {
		t.Fatalf("an older build must still start: %v", err)
	}
	if v, dirty := version(t, pool); v != len(dbtest.Migrations(t)) || dirty {
		t.Errorf("version, dirty = %d, %v", v, dirty)
	}
}

func TestMigrateReportsFailure(t *testing.T) {
	pool := dbtest.NewEmpty(t)
	url := dbtest.URL(t, pool)
	broken := fstest.MapFS{"000001_broken.up.sql": {Data: []byte("CREATE TABLE half (); SELECT nope")}}
	for range 2 { // and keeps refusing to start until someone looks at it
		if err := db.Migrate(url, broken, slog.New(slog.DiscardHandler)); err == nil {
			t.Fatal("want an error")
		}
	}
}
