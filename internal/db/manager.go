package db

import (
	"database/sql"
	"embed"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/project/*.sql
var projectMigrations embed.FS

//go:embed migrations/registry/*.sql
var registryMigrations embed.FS

// Manager handles database connections for both the global registry
// and per-project databases.
type Manager struct {
	registryDB   *sql.DB
	registryPath string

	mu         sync.Mutex
	projectDBs map[string]*projectDB // keyed by absolute path
}

type projectDB struct {
	*sql.DB
	// backupChecked is when this process last made sure a daily backup exists.
	backupChecked time.Time
}

// NewManager creates a new database manager and initializes the global registry
// at the default location (~/.tasks/registry.db).
func NewManager() (*Manager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("getting home directory: %w", err)
	}
	return NewManagerWithRegistryDir(filepath.Join(home, ".tasks"))
}

// NewManagerWithRegistryDir creates a new database manager with the registry
// in the specified directory. Useful for testing with isolated registries.
func NewManagerWithRegistryDir(registryDir string) (*Manager, error) {
	if err := os.MkdirAll(registryDir, 0755); err != nil {
		return nil, fmt.Errorf("creating registry directory: %w", err)
	}

	registryPath := filepath.Join(registryDir, "registry.db")
	registryDB, err := openDB(registryPath)
	if err != nil {
		return nil, fmt.Errorf("opening registry database: %w", err)
	}

	backupDir := filepath.Join(registryDir, "backups", "registry")
	if err := migrate(registryDB, registryMigrations, "migrations/registry", backupDir); err != nil {
		registryDB.Close()
		return nil, fmt.Errorf("running registry migrations: %w", err)
	}

	dailyBackup(registryDB, backupDir)

	return &Manager{
		registryDB:   registryDB,
		registryPath: registryPath,
		projectDBs:   make(map[string]*projectDB),
	}, nil
}

// RegistryDB returns the global registry database connection.
func (m *Manager) RegistryDB() *sql.DB {
	return m.registryDB
}

// RegistryDir returns the directory of the global registry.
func (m *Manager) RegistryDir() string {
	return filepath.Dir(m.registryPath)
}

// ProjectDB returns a database connection for the given project path.
// The path should be the absolute path to the project root (containing .tasks/).
// Connections are cached and reused.
func (m *Manager) ProjectDB(projectPath string) (*sql.DB, error) {
	absPath, err := filepath.Abs(projectPath)
	if err != nil {
		return nil, fmt.Errorf("resolving path: %w", err)
	}

	dbPath := filepath.Join(absPath, ".tasks", "tasks.db")

	m.mu.Lock()
	defer m.mu.Unlock()

	backupDir := m.BackupDir(absPath)

	p, ok := m.projectDBs[dbPath]
	if !ok {
		db, err := openDB(dbPath)
		if err != nil {
			return nil, fmt.Errorf("opening project database at %s: %w", dbPath, err)
		}
		if err := migrate(db, projectMigrations, "migrations/project", backupDir); err != nil {
			db.Close()
			return nil, fmt.Errorf("running project migrations: %w", err)
		}
		p = &projectDB{DB: db}
		m.projectDBs[dbPath] = p
	}

	// MCP servers live for days, so checking only on open would miss most of them.
	if time.Since(p.backupChecked) > backupCheckInterval {
		p.backupChecked = time.Now()
		dailyBackup(p.DB, backupDir)
	}
	return p.DB, nil
}

// InitProject creates the .tasks/ directory and initializes the project database.
func (m *Manager) InitProject(projectPath, slug, name string) error {
	absPath, err := filepath.Abs(projectPath)
	if err != nil {
		return fmt.Errorf("resolving path: %w", err)
	}

	tasksDir := filepath.Join(absPath, ".tasks")
	if err := os.MkdirAll(tasksDir, 0755); err != nil {
		return fmt.Errorf("creating .tasks directory: %w", err)
	}

	db, err := m.ProjectDB(absPath)
	if err != nil {
		return fmt.Errorf("initializing project database: %w", err)
	}

	// Set project metadata
	_, err = db.Exec(`INSERT OR REPLACE INTO meta (key, value) VALUES ('project_slug', ?), ('project_name', ?), ('schema_version', '1')`,
		slug, name)
	if err != nil {
		return fmt.Errorf("setting project metadata: %w", err)
	}

	return nil
}

// BackupProject creates a consistent backup of a project's database using VACUUM INTO.
// The dest path must not already exist.
func (m *Manager) BackupProject(projectPath, destPath string) error {
	db, err := m.ProjectDB(projectPath)
	if err != nil {
		return fmt.Errorf("opening project database: %w", err)
	}

	_, err = db.Exec("VACUUM INTO ?", destPath)
	if err != nil {
		return fmt.Errorf("backup failed: %w", err)
	}

	return nil
}

// Close closes all database connections.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var errs []error

	for path, db := range m.projectDBs {
		if err := db.Close(); err != nil {
			errs = append(errs, fmt.Errorf("closing %s: %w", path, err))
		}
	}

	if err := m.registryDB.Close(); err != nil {
		errs = append(errs, fmt.Errorf("closing registry: %w", err))
	}

	if len(errs) > 0 {
		return fmt.Errorf("closing databases: %v", errs)
	}
	return nil
}

// openDB opens a SQLite database. Every setting goes through the DSN because
// pragmas are per connection and database/sql opens connections on demand: a
// pragma run once through Exec would reach only the first of them.
//
// Several processes share each file (one MCP server per client plus the CLI),
// so writers wait for each other, and transactions take the write lock up front
// instead of failing when a read later turns into a write.
func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", dsn(path,
		"_pragma=busy_timeout(10000)",
		"_pragma=journal_mode(WAL)",
		"_pragma=foreign_keys(1)",
		"_txlock=immediate",
	))
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// dsn appends driver options to a file path. The driver splits at the first
// "?", so a path that contains one has to be passed as an escaped URI.
func dsn(path string, options ...string) string {
	if strings.Contains(path, "?") {
		path = "file:" + (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	}
	return path + "?" + strings.Join(options, "&")
}

// migrate brings a database up to date. An existing database is backed up and
// the backup verified first; without that backup the migration does not run.
func migrate(db *sql.DB, fs embed.FS, dir, backupDir string) error {
	latest, err := latestVersion(fs, dir)
	if err != nil {
		return err
	}

	// Another process may be migrating the same file. Each migration is one
	// transaction, so the loser fails cleanly and finds the work done on retry.
	for attempt := 0; ; attempt++ {
		current, err := schemaVersion(db)
		if err != nil {
			return fmt.Errorf("reading schema version: %w", err)
		}
		if current >= latest {
			return nil
		}
		if current > 0 {
			name := fmt.Sprintf("%sv%03d_%s.db", migrationPrefix, current, time.Now().Format("20060102_150405"))
			if err := verifiedBackup(db, filepath.Join(backupDir, name)); err != nil {
				return fmt.Errorf("backup before migration failed, database left unchanged: %w", err)
			}
			prune(backupDir, migrationPrefix, migrationBackupsKept)
		}
		err = runMigrations(db, fs, dir)
		if err == nil {
			return nil
		}
		if attempt >= 5 {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func runMigrations(db *sql.DB, fs embed.FS, dir string) error {
	goose.SetBaseFS(fs)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("sqlite3"); err != nil {
		return fmt.Errorf("setting dialect: %w", err)
	}
	if err := goose.Up(db, dir); err != nil {
		return fmt.Errorf("running migrations: %w", err)
	}
	return nil
}
