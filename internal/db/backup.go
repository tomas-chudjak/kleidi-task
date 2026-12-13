package db

import (
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// dailyBackupsKept is how many automatic daily backups each database keeps.
	dailyBackupsKept = 14
	// migrationBackupsKept is how many pre-migration backups each database keeps.
	migrationBackupsKept = 5
	// backupCheckInterval limits how often a long-lived process looks whether
	// today's backup exists.
	backupCheckInterval = time.Hour

	dailyPrefix     = "auto_"
	migrationPrefix = "premigrate_"
)

// BackupDir returns the directory holding the automatic backups of a project.
// It lives next to the registry rather than in the project, so deleting or
// resetting the project directory cannot take the backups with it.
func (m *Manager) BackupDir(projectPath string) string {
	absPath, err := filepath.Abs(projectPath)
	if err != nil {
		absPath = projectPath
	}
	sum := sha256.Sum256([]byte(absPath))
	name := filepath.Base(absPath) + "-" + hex.EncodeToString(sum[:4])
	return filepath.Join(filepath.Dir(m.registryPath), "backups", name)
}

// LatestBackup returns the newest automatic backup of a project, or ok=false
// when there is none.
func (m *Manager) LatestBackup(projectPath string) (path string, at time.Time, ok bool) {
	matches, _ := filepath.Glob(filepath.Join(globEscape(m.BackupDir(projectPath)), "*.db"))
	for _, f := range matches {
		info, err := os.Stat(f)
		if err != nil {
			continue
		}
		if !ok || info.ModTime().After(at) {
			path, at, ok = f, info.ModTime(), true
		}
	}
	return path, at, ok
}

// dailyBackup makes today's backup unless it already exists. A failure is
// logged, never returned: a full disk must not stop the user from working.
func dailyBackup(db *sql.DB, dir string) {
	dest := filepath.Join(dir, dailyPrefix+time.Now().Format("20060102")+".db")
	if _, err := os.Stat(dest); err == nil {
		return
	}
	if err := verifiedBackup(db, dest); err != nil {
		slog.Warn("automatic backup failed", "dest", dest, "err", err)
		return
	}
	prune(dir, dailyPrefix, dailyBackupsKept)
}

// verifiedBackup snapshots db into dest and proves the copy is readable. The
// snapshot is built under a temporary name, so dest is either complete or absent
// even when two processes race for the same file.
func verifiedBackup(db *sql.DB, dest string) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating backup directory: %w", err)
	}
	tmp := filepath.Join(dir, fmt.Sprintf(".tmp_%d_%d", os.Getpid(), time.Now().UnixNano()))
	defer os.Remove(tmp)

	if _, err := db.Exec("VACUUM INTO ?", tmp); err != nil {
		return fmt.Errorf("writing backup: %w", err)
	}
	if err := CheckIntegrity(tmp); err != nil {
		return fmt.Errorf("verifying backup: %w", err)
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return fmt.Errorf("protecting backup: %w", err)
	}
	return os.Rename(tmp, dest)
}

// CheckIntegrity opens a database file read-only and runs SQLite's integrity
// check on it.
func CheckIntegrity(path string) error {
	db, err := sql.Open("sqlite", dsn(path, "_pragma=busy_timeout(10000)", "_pragma=query_only(1)"))
	if err != nil {
		return err
	}
	defer db.Close()

	var result string
	if err := db.QueryRow("PRAGMA integrity_check(1)").Scan(&result); err != nil {
		return err
	}
	if result != "ok" {
		return fmt.Errorf("integrity check: %s", result)
	}
	return nil
}

// prune removes the oldest backups with the given prefix beyond keep. Only
// files this package named are ever considered.
func prune(dir, prefix string, keep int) {
	files, err := filepath.Glob(filepath.Join(globEscape(dir), prefix+"*.db"))
	if err != nil || len(files) <= keep {
		return
	}
	// The names embed the timestamp, so lexical order is age order.
	sort.Strings(files)
	for _, f := range files[:len(files)-keep] {
		os.Remove(f)
	}
}

// schemaVersion returns the applied migration version, or 0 for a database
// that has never been migrated.
func schemaVersion(db *sql.DB) (int64, error) {
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'goose_db_version'").Scan(&n); err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, nil
	}
	var v int64
	err := db.QueryRow("SELECT COALESCE(MAX(version_id), 0) FROM goose_db_version WHERE is_applied = 1").Scan(&v)
	return v, err
}

// latestVersion returns the highest migration version embedded in the binary.
func latestVersion(fs embed.FS, dir string) (int64, error) {
	entries, err := fs.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var latest int64
	for _, e := range entries {
		num, _, _ := strings.Cut(e.Name(), "_")
		v, err := strconv.ParseInt(num, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("migration %q has no version prefix", e.Name())
		}
		latest = max(latest, v)
	}
	return latest, nil
}

func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(s)
}
