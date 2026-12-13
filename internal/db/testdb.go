package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// NewTestProjectDB creates a throwaway project database with the same
// connection settings as production. It is a file, not ":memory:", because
// every pooled connection to ":memory:" would see its own empty database.
// Intended for use in tests only.
func NewTestProjectDB(t *testing.T) *sql.DB {
	t.Helper()
	dir := t.TempDir()
	db, err := openDB(filepath.Join(dir, "tasks.db"))
	if err != nil {
		t.Fatalf("opening test db: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	if err := migrate(db, projectMigrations, "migrations/project", filepath.Join(dir, "backups")); err != nil {
		t.Fatalf("running migrations: %v", err)
	}
	return db
}
