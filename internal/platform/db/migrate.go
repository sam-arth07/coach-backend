package db

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	migratepgx "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Migrate applies every pending migration in files, which are at its root. It
// keeps the same schema_migrations table as the migrate CLI, so the two can be
// mixed, and takes a database lock, so two instances can start at once.
//
// A database that is ahead of this build is left alone: that is what rolling
// back a deploy looks like. So is a newer build whose migration failed (dirty):
// this one must still be able to restart, or a failed deploy takes the API down.
func Migrate(databaseURL string, files fs.FS, log *slog.Logger) (err error) {
	connCfg, err := pgx.ParseConfig(directURL(databaseURL))
	if err != nil {
		return fmt.Errorf("parse database url: %w", err)
	}
	connCfg.ConnectTimeout = connectTimeout

	source, err := iofs.New(files, ".")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	latest, err := latestVersion(source)
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}

	conn := stdlib.OpenDB(*connCfg)
	driver, err := migratepgx.WithInstance(conn, &migratepgx.Config{})
	if err != nil {
		return errors.Join(fmt.Errorf("connect for migrations: %w", err), conn.Close())
	}
	m, err := migrate.NewWithInstance("iofs", source, "pgx5", driver)
	if err != nil {
		return errors.Join(fmt.Errorf("prepare migrations: %w", err), driver.Close())
	}
	defer func() {
		sourceErr, dbErr := m.Close()
		err = errors.Join(err, sourceErr, dbErr)
	}()

	before, dirty, err := m.Version()
	if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
		return fmt.Errorf("read schema version: %w", err)
	}
	if before > latest {
		log.Warn("database is ahead of this build, not migrating", "database", before, "build", latest, "dirty", dirty)
		return nil
	}

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}
	log.Info("database schema is up to date", "from", before, "to", latest)
	return nil
}

func latestVersion(source interface {
	First() (uint, error)
	Next(uint) (uint, error)
}) (uint, error) {
	version, err := source.First()
	if err != nil {
		return 0, err
	}
	for {
		next, err := source.Next(version)
		if errors.Is(err, fs.ErrNotExist) {
			return version, nil
		}
		if err != nil {
			return 0, err
		}
		version = next
	}
}

// directURL turns Neon's pooled address, which its dashboard offers by
// default, into the direct one. The pooler hands each transaction to any
// connection, so the lock held during a migration would not hold there.
func directURL(databaseURL string) string {
	u, err := url.Parse(databaseURL)
	if err != nil || !strings.HasSuffix(u.Hostname(), ".neon.tech") {
		return databaseURL
	}
	u.Host = strings.Replace(u.Host, "-pooler.", ".", 1)
	return u.String()
}
