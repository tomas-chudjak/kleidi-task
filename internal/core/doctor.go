package core

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/tomas-chudjak/kleidi-task/internal/db"
)

// ProjectHealth is the result of checking one project's stored data.
type ProjectHealth struct {
	Project  Project   `json:"project"`
	Backup   string    `json:"backup,omitempty"`
	BackupAt time.Time `json:"backup_at,omitzero"`
	// Problems is empty for a healthy project.
	Problems []string `json:"problems,omitempty"`
}

// Doctor checks the data of every registered project. It only reads: a problem
// is reported, never repaired.
func (s *ProjectService) Doctor(ctx context.Context) ([]ProjectHealth, error) {
	projects, err := s.List()
	if err != nil {
		return nil, err
	}
	result := make([]ProjectHealth, 0, len(projects))
	for _, p := range projects {
		h := ProjectHealth{Project: p}
		if path, at, ok := s.manager.LatestBackup(p.Path); ok {
			h.Backup, h.BackupAt = path, at
		}
		if !p.HasDatabase() {
			h.Problems = append(h.Problems, "database is missing — run 'klt project prune' if the project is gone")
			result = append(result, h)
			continue
		}
		dbPath := filepath.Join(p.Path, ".tasks", "tasks.db")
		if err := db.CheckIntegrity(dbPath); err != nil {
			h.Problems = append(h.Problems, fmt.Sprintf("database is damaged: %v", err))
		}
		if h.Backup == "" {
			h.Problems = append(h.Problems, "no automatic backup yet — it is made the next time the project is used")
		}
		if trackedByGit(ctx, p.Path) {
			h.Problems = append(h.Problems, "tasks.db is tracked by git, so a checkout, reset or stash can overwrite it — run 'git rm --cached .tasks/tasks.db' and ignore .tasks/")
		}
		result = append(result, h)
	}
	if home := (Project{Slug: "registry directory", Path: filepath.Dir(s.manager.RegistryDir())}); home.HasDatabase() && s.isRegistryOnly(home.Path) {
		// Earlier versions took the registry for a project when there was no other.
		result = append(result, ProjectHealth{Project: home, Problems: []string{fmt.Sprintf(
			"%s holds tasks that were created outside of any project — read them with 'klt export --path %s' and add them to the right project with 'klt import'",
			filepath.Join(s.manager.RegistryDir(), "tasks.db"), home.Path)}})
	}
	return result, nil
}

func trackedByGit(ctx context.Context, projectPath string) bool {
	return exec.CommandContext(ctx, "git", "-C", projectPath, "ls-files", "--error-unmatch", ".tasks/tasks.db").Run() == nil
}

// Prune removes registry entries whose project directory no longer exists and
// returns them. With dryRun it only reports them. No file is ever deleted.
func (s *ProjectService) Prune(dryRun bool) ([]Project, error) {
	projects, err := s.List()
	if err != nil {
		return nil, err
	}
	var gone []Project
	for _, p := range projects {
		if p.HasDatabase() {
			continue
		}
		if !dryRun {
			if err := s.unregister(p.ID); err != nil {
				return gone, err
			}
		}
		gone = append(gone, p)
	}
	return gone, nil
}

func (s *ProjectService) unregister(id int64) error {
	if _, err := s.manager.RegistryDB().Exec("DELETE FROM projects WHERE id = ?", id); err != nil {
		return fmt.Errorf("removing project from registry: %w", err)
	}
	return nil
}
