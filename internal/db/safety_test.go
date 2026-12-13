package db

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/pressly/goose/v3"
)

// oldProject creates a project whose database stops at the given migration and
// holds one task, like one written by an earlier release.
func oldProject(t *testing.T, version int64) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(filepath.Join(dir, ".tasks", "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	goose.SetBaseFS(projectMigrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(db, "migrations/project", version); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO tasks (title, description) VALUES ('old task', 'old text')"); err != nil {
		t.Fatal(err)
	}
	return dir
}

func newManager(t *testing.T, registryDir string) *Manager {
	t.Helper()
	m, err := NewManagerWithRegistryDir(registryDir)
	if err != nil {
		t.Fatalf("opening manager: %v", err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func TestMigrationBacksUpExistingDatabaseFirst(t *testing.T) {
	project := oldProject(t, 15)
	m := newManager(t, t.TempDir())
	db, err := m.ProjectDB(project)
	if err != nil {
		t.Fatal(err)
	}

	backups, _ := filepath.Glob(filepath.Join(m.BackupDir(project), migrationPrefix+"v015_*.db"))
	if len(backups) != 1 {
		t.Fatalf("expected one pre-migration backup, got %v", backups)
	}
	old, err := openDB(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if v, _ := schemaVersion(old); v != 15 {
		t.Errorf("backup should hold the old schema, got version %d", v)
	}
	for name, d := range map[string]*sql.DB{"backup": old, "migrated": db} {
		var title, description string
		if err := d.QueryRow("SELECT title, description FROM tasks WHERE id = 1").Scan(&title, &description); err != nil || title != "old task" || description != "old text" {
			t.Errorf("%s lost the task: %q %q %v", name, title, description, err)
		}
	}
}

func TestMigrationDoesNotRunWithoutBackup(t *testing.T) {
	project := oldProject(t, 15)
	m := newManager(t, t.TempDir())
	// A file where the backup directory should be makes every backup fail.
	dir := m.BackupDir(project)
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ProjectDB(project); err == nil {
		t.Fatal("expected the open to fail")
	}
	db, err := openDB(filepath.Join(project, ".tasks", "tasks.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if v, _ := schemaVersion(db); v != 15 {
		t.Errorf("database was migrated to %d without a backup", v)
	}
}

func TestDailyBackupIsMadeOnceAndPruned(t *testing.T) {
	project := oldProject(t, 15)
	m := newManager(t, t.TempDir())
	dir := m.BackupDir(project)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 20; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s202001%02d.db", dailyPrefix, i)), nil, 0o600)
	}
	keep := filepath.Join(dir, "my-own-copy.db")
	os.WriteFile(keep, nil, 0o600)

	if _, err := m.ProjectDB(project); err != nil {
		t.Fatal(err)
	}
	daily, _ := filepath.Glob(filepath.Join(dir, dailyPrefix+"*.db"))
	if len(daily) != dailyBackupsKept {
		t.Errorf("expected %d daily backups, got %d", dailyBackupsKept, len(daily))
	}
	latest, _, ok := m.LatestBackup(project)
	if !ok {
		t.Fatal("no backup found")
	}
	if err := CheckIntegrity(latest); err != nil {
		t.Errorf("latest backup is not usable: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Error("pruning removed a file it did not create")
	}
	if tmp, _ := filepath.Glob(filepath.Join(dir, ".tmp_*")); len(tmp) > 0 {
		t.Errorf("temporary files left behind: %v", tmp)
	}
}

// Each manager has its own connections, just like a separate klt process.
func TestConcurrentProcessesOpenMigrateAndWrite(t *testing.T) {
	const processes, writes = 8, 25
	project := oldProject(t, 15)
	registry := t.TempDir()

	var wg sync.WaitGroup
	errs := make(chan error, processes*writes)
	for p := 0; p < processes; p++ {
		db, err := openDB(filepath.Join(project, ".tasks", "tasks.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < writes; i++ {
				if _, err := db.Exec("INSERT INTO tasks (title) VALUES ('x')"); err != nil {
					errs <- err
				}
			}
		}()
	}
	// Migrating while the others write must neither fail nor lose their rows.
	m := newManager(t, registry)
	if _, err := m.ProjectDB(project); err != nil {
		t.Errorf("migrating under load: %v", err)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("write failed: %v", err)
	}

	db, _ := m.ProjectDB(project)
	var n int
	db.QueryRow("SELECT COUNT(*) FROM tasks").Scan(&n)
	if n != processes*writes+1 {
		t.Errorf("expected %d tasks, got %d", processes*writes+1, n)
	}
}

func TestForeignKeysHoldOnEveryConnection(t *testing.T) {
	db := NewTestProjectDB(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		conn, err := db.Conn(ctx) // kept open, so each round gets a new connection
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		var on int
		if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on); err != nil || on != 1 {
			t.Errorf("connection %d: foreign_keys=%d err=%v", i, on, err)
		}
	}
}

func TestPathWithQuestionMark(t *testing.T) {
	path := filepath.Join(t.TempDir(), "what? 100%.db")
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE t (x)"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("database was created somewhere else: %v", err)
	}
}
