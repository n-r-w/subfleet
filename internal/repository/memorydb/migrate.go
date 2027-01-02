package memorydb

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
)

// migrationsDir locates the derived index schema migrations within the embedded filesystem.
const migrationsDir = "migrations"

// migrationFiles contains the embedded derived index schema.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// migrate checks the derived schema version and applies any pending migrations.
func migrate(ctx context.Context, writer *sql.DB) error {
	migrations, err := fs.Sub(migrationFiles, migrationsDir)
	if err != nil {
		return fmt.Errorf("open derived index migrations: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, writer, migrations, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return fmt.Errorf("initialize derived index migrations: %w", err)
	}
	current, target, err := provider.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("read derived index schema version: %w", err)
	}
	// Only fresh files and versions covered by the compatible migration chain can be opened.
	baseline := provider.ListSources()[0].Version
	if current != 0 && (current < baseline || current > target) {
		return fmt.Errorf("unsupported derived index schema version %d (supported %d–%d); rebuild the memory index",
			current, baseline, target)
	}
	if _, err = provider.Up(ctx); err != nil {
		return fmt.Errorf("apply derived index schema migrations: %w", err)
	}
	return nil
}
