package session

import (
	"context"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
)

// migrationsDir is the directory containing the forward SQLite migrations.
const migrationsDir = "migrations"

// migrationFiles contains the SQL migrations shipped with this binary.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrate checks schema compatibility and applies pending migrations on the writer.
func (s *Service) migrate(ctx context.Context) error {
	migrations, err := fs.Sub(migrationFiles, migrationsDir)
	if err != nil {
		return fmt.Errorf("open embedded SQLite migrations: %w", err)
	}
	provider, err := goose.NewProvider(
		goose.DialectSQLite3, s.writer, migrations, goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return fmt.Errorf("initialize SQLite migrations: %w", err)
	}
	current, target, err := provider.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("read SQLite schema version: %w", err)
	}
	if current > target {
		return fmt.Errorf("unsupported SQLite schema version %d (this binary supports %d)", current, target)
	}
	if _, migrationErr := provider.Up(ctx); migrationErr != nil {
		return fmt.Errorf("apply SQLite schema migrations: %w", migrationErr)
	}
	return nil
}
