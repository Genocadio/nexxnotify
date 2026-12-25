package db

import (
	"embed"
	"errors"
	"fmt"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

func MigrateUp(databaseURL string) error {
	src, err := iofs.New(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("load embedded migrations: %w", err)
	}

	connCfg, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return fmt.Errorf("parse database URL: %w", err)
	}
	sqldb := stdlib.OpenDB(*connCfg)
	defer func() {
		// Close error is not actionable after migration; nothing to do.
		_ = sqldb.Close()
	}()

	driver, err := postgres.WithInstance(sqldb, &postgres.Config{})
	if err != nil {
		return fmt.Errorf("create migrate driver: %w", err)
	}

	m, err := migrate.NewWithInstance("iofs", src, "postgres", driver)
	if err != nil {
		return fmt.Errorf("create migrator: %w", err)
	}
	if err := recoverBrokenMigration4(m); err != nil {
		return err
	}
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// brokenMigration is the version whose first release could never apply: it
// inserted NULL into a primary-key column. Postgres runs a migration file as
// one transaction, so a database left dirty at this version holds none of its
// changes and can safely go back to the version before it, then apply the fix.
const brokenMigration = 4

func recoverBrokenMigration4(m *migrate.Migrate) error {
	version, dirty, err := m.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read migration version: %w", err)
	}
	if !dirty || version != brokenMigration {
		return nil
	}
	if err := m.Force(brokenMigration - 1); err != nil {
		return fmt.Errorf("reset failed migration %d: %w", brokenMigration, err)
	}
	return nil
}
