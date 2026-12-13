package core

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tomas-chudjak/kleidi-task/internal/claude"
	"github.com/tomas-chudjak/kleidi-task/internal/config"
	"github.com/tomas-chudjak/kleidi-task/internal/db"
)

// ProjectService handles project registration and detection.
type ProjectService struct {
	manager *db.Manager
}

// NewProjectService creates a new ProjectService.
func NewProjectService(manager *db.Manager) *ProjectService {
	return &ProjectService{manager: manager}
}

// Init initializes a new project in the given directory.
func (s *ProjectService) Init(dir, name string) (Project, error) {
	absPath, err := filepath.Abs(dir)
	if err != nil {
		return Project{}, fmt.Errorf("resolving path: %w", err)
	}

	// Check if already initialized
	tasksDir := filepath.Join(absPath, ".tasks")
	if _, err := os.Stat(tasksDir); err == nil {
		return Project{}, fmt.Errorf("%w: .tasks already exists in %s", ErrAlreadyExists, absPath)
	}

	slug := slugFromPath(absPath)
	if name == "" {
		name = filepath.Base(absPath)
	}

	// Initialize the project database (creates .tasks/ dir + runs migrations)
	if err := s.manager.InitProject(absPath, slug, name); err != nil {
		return Project{}, fmt.Errorf("initializing project: %w", err)
	}

	// Git would overwrite a tracked database on checkout, so keep it out of the
	// repository. A project that wants to share other files can edit this one.
	if err := os.WriteFile(filepath.Join(tasksDir, ".gitignore"), []byte("*.db\n*.db-*\nbackups/\n.gitignore\n"), 0o644); err != nil {
		return Project{}, fmt.Errorf("writing .tasks/.gitignore: %w", err)
	}

	// Register in global registry
	registryDB := s.manager.RegistryDB()
	_, err = registryDB.Exec(
		`INSERT INTO projects (slug, name, path) VALUES (?, ?, ?)`,
		slug, name, absPath,
	)
	if err != nil {
		return Project{}, fmt.Errorf("registering project: %w", err)
	}

	// Install Claude Code skills for this project
	if err := claude.InstallSkills(absPath); err != nil {
		return Project{}, fmt.Errorf("installing claude skills: %w", err)
	}

	return Project{
		Slug: slug,
		Name: name,
		Path: absPath,
	}, nil
}

// DetectProject walks up from the given directory looking for a .tasks/ directory.
// Returns the project path or ErrNoProject if not found.
//
// Inside a linked git worktree the main checkout is searched first. A worktree is
// temporary: a database of its own, which appears when .tasks/ is tracked by git,
// would be deleted along with it.
func (s *ProjectService) DetectProject(startDir string) (string, error) {
	absPath, err := filepath.Abs(startDir)
	if err != nil {
		return "", fmt.Errorf("resolving path: %w", err)
	}

	if wt, ok := linkedWorktree(absPath); ok {
		// Only a database inside the main checkout counts. One further up belongs
		// to something else, and the worktree's own comes before it.
		found, ok := s.findTasksDir(filepath.Join(wt.main, wt.rel))
		if ok && isWithin(wt.main, found) && (Project{Path: found}).HasDatabase() {
			return found, nil
		}
	}
	if found, ok := s.findTasksDir(absPath); ok {
		return found, nil
	}
	return "", ErrNoProject
}

// findTasksDir returns the closest directory at or above dir that has .tasks/.
// dir itself does not have to exist.
func (s *ProjectService) findTasksDir(dir string) (string, bool) {
	const maxDepth = 20
	for i := 0; i < maxDepth; i++ {
		if info, err := os.Stat(filepath.Join(dir, ".tasks")); err == nil && info.IsDir() && !s.isRegistryOnly(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break // reached filesystem root
		}
		dir = parent
	}
	return "", false
}

// isRegistryOnly reports whether dir/.tasks is the global registry and not a
// project. It sits in the home directory, so without this check every directory
// below it that has no project would silently write its tasks there.
func (s *ProjectService) isRegistryOnly(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, ".tasks", "registry.db")); err != nil {
		return false
	}
	if s.manager == nil {
		return true
	}
	_, err := s.GetByPath(dir)
	return err != nil
}

func isWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// worktree locates a path inside a linked git worktree.
type worktree struct {
	root string // the worktree
	main string // the main checkout it belongs to
	rel  string // the path, relative to either
}

// linkedWorktree finds the linked git worktree a path is in. ok is false
// anywhere else, submodules included.
func linkedWorktree(path string) (worktree, bool) {
	for root := path; ; root = filepath.Dir(root) {
		gitPath := filepath.Join(root, ".git")
		info, err := os.Lstat(gitPath)
		if err != nil {
			if filepath.Dir(root) == root {
				return worktree{}, false
			}
			continue
		}
		if info.IsDir() {
			return worktree{}, false
		}

		// In a linked worktree .git is a file: "gitdir: <main>/.git/worktrees/<name>",
		// and that directory holds a commondir file pointing at <main>/.git.
		data, err := os.ReadFile(gitPath)
		if err != nil {
			return worktree{}, false
		}
		gitDir, found := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
		if !found {
			return worktree{}, false
		}
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(root, gitDir)
		}
		common, err := os.ReadFile(filepath.Join(gitDir, "commondir"))
		if err != nil {
			return worktree{}, false
		}
		commonDir := strings.TrimSpace(string(common))
		if !filepath.IsAbs(commonDir) {
			commonDir = filepath.Join(gitDir, commonDir)
		}
		if filepath.Base(commonDir) != ".git" {
			return worktree{}, false // bare repository, there is no main checkout
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return worktree{}, false
		}
		return worktree{root: root, main: filepath.Dir(commonDir), rel: rel}, true
	}
}

// List returns all registered projects.
func (s *ProjectService) List() ([]Project, error) {
	registryDB := s.manager.RegistryDB()
	rows, err := registryDB.Query(
		`SELECT id, slug, name, path, last_seen_at, created_at, cached_todo_count, cached_doing_count, cached_total_count FROM projects ORDER BY last_seen_at DESC`,
	)
	if err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	defer rows.Close()

	var projects []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Slug, &p.Name, &p.Path, &p.LastSeenAt, &p.CreatedAt, &p.CachedTodoCount, &p.CachedDoingCount, &p.CachedTotalCount); err != nil {
			return nil, fmt.Errorf("scanning project: %w", err)
		}
		projects = append(projects, p)
	}

	return projects, rows.Err()
}

// GetBySlug returns a project by its slug.
func (s *ProjectService) GetBySlug(slug string) (Project, error) {
	registryDB := s.manager.RegistryDB()
	var p Project
	err := registryDB.QueryRow(
		`SELECT id, slug, name, path, last_seen_at, created_at, cached_todo_count, cached_doing_count, cached_total_count FROM projects WHERE slug = ?`,
		slug,
	).Scan(&p.ID, &p.Slug, &p.Name, &p.Path, &p.LastSeenAt, &p.CreatedAt, &p.CachedTodoCount, &p.CachedDoingCount, &p.CachedTotalCount)
	if err != nil {
		if err == sql.ErrNoRows {
			return Project{}, fmt.Errorf("project '%s': %w", slug, ErrProjectNotFound)
		}
		return Project{}, fmt.Errorf("getting project: %w", err)
	}
	return p, nil
}

// GetByPath returns a project by its absolute path on disk. Used by surfaces
// that resolved a project from the working directory and need its registry
// name (e.g. the header line of a rendered task list).
func (s *ProjectService) GetByPath(path string) (Project, error) {
	registryDB := s.manager.RegistryDB()
	var p Project
	err := registryDB.QueryRow(
		`SELECT id, slug, name, path, last_seen_at, created_at, cached_todo_count, cached_doing_count, cached_total_count FROM projects WHERE path = ?`,
		path,
	).Scan(&p.ID, &p.Slug, &p.Name, &p.Path, &p.LastSeenAt, &p.CreatedAt, &p.CachedTodoCount, &p.CachedDoingCount, &p.CachedTotalCount)
	if err != nil {
		if err == sql.ErrNoRows {
			return Project{}, fmt.Errorf("project at '%s': %w", path, ErrProjectNotFound)
		}
		return Project{}, fmt.Errorf("getting project: %w", err)
	}
	return p, nil
}

// TaskServiceFor returns a TaskService for the given project path.
func (s *ProjectService) TaskServiceFor(projectPath string) (*TaskService, error) {
	db, err := s.manager.ProjectDB(projectPath)
	if err != nil {
		return nil, fmt.Errorf("getting project database: %w", err)
	}
	ts := NewTaskService(db)
	ts.SetHooks(NewHookService(projectPath))
	ts.SetTemplates(NewTemplateService(db))
	for _, ct := range config.Load(projectPath).CustomTypes {
		ts.customTypes = append(ts.customTypes, ct.Name)
	}
	return ts, nil
}

// UserService returns a UserService using the registry database.
func (s *ProjectService) UserService() *UserService {
	return NewUserService(s.manager.RegistryDB())
}

// HookServiceFor returns a HookService for the given project path.
func (s *ProjectService) HookServiceFor(projectPath string) *HookService {
	return NewHookService(projectPath)
}

// CategoryServiceFor returns a CategoryService for the given project path.
func (s *ProjectService) CategoryServiceFor(projectPath string) (*CategoryService, error) {
	db, err := s.manager.ProjectDB(projectPath)
	if err != nil {
		return nil, fmt.Errorf("getting project database: %w", err)
	}
	return NewCategoryService(db), nil
}

// WorkflowServiceFor returns a WorkflowService for the given project path.
func (s *ProjectService) WorkflowServiceFor(projectPath string) (*WorkflowService, error) {
	db, err := s.manager.ProjectDB(projectPath)
	if err != nil {
		return nil, fmt.Errorf("getting project database: %w", err)
	}
	wf := NewWorkflowService(db)
	wf.workDir = s.workDirFor(projectPath)
	wf.tasks.SetHooks(NewHookService(projectPath))
	return wf, nil
}

// workDirFor returns where phase triggers of a project run. A caller in a linked
// worktree wants its own code tested, although the tasks live in the main checkout.
func (s *ProjectService) workDirFor(projectPath string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return projectPath
	}
	wt, ok := linkedWorktree(cwd)
	if !ok {
		return projectPath
	}
	if detected, err := s.DetectProject(cwd); err != nil || detected != projectPath {
		return projectPath
	}
	rel, err := filepath.Rel(wt.main, projectPath)
	if err != nil || !isWithin(wt.main, projectPath) {
		return projectPath
	}
	dir := filepath.Join(wt.root, rel)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return projectPath
	}
	return dir
}

// TemplateServiceFor returns a TemplateService for the given project path.
func (s *ProjectService) TemplateServiceFor(projectPath string) (*TemplateService, error) {
	db, err := s.manager.ProjectDB(projectPath)
	if err != nil {
		return nil, fmt.Errorf("getting project database: %w", err)
	}
	return NewTemplateService(db), nil
}

// ConfigServiceFor returns a ConfigService for the given project path.
func (s *ProjectService) ConfigServiceFor(projectPath string) (*ConfigService, error) {
	db, err := s.manager.ProjectDB(projectPath)
	if err != nil {
		return nil, fmt.Errorf("getting project database: %w", err)
	}
	return NewConfigService(db), nil
}

// Backup creates a consistent backup of the project's database.
// If destPath is empty, it defaults to .tasks/backups/tasks_<timestamp>.db
// Returns the path where the backup was written.
func (s *ProjectService) Backup(projectPath, destPath string) (string, error) {
	absPath, err := filepath.Abs(projectPath)
	if err != nil {
		return "", fmt.Errorf("resolving path: %w", err)
	}

	if destPath == "" {
		backupDir := filepath.Join(absPath, ".tasks", "backups")
		if err := os.MkdirAll(backupDir, 0755); err != nil {
			return "", fmt.Errorf("creating backup directory: %w", err)
		}
		now := time.Now()
		destPath = filepath.Join(backupDir, fmt.Sprintf("tasks_%s.db", now.Format("20060102_150405")))
	}

	if err := s.manager.BackupProject(absPath, destPath); err != nil {
		return "", err
	}

	return destPath, nil
}

// InstallSkills installs or updates Claude Code skills in the project directory.
// Safe to call on already-initialized projects.
func (s *ProjectService) InstallSkills(dir string) error {
	absPath, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving path: %w", err)
	}
	return claude.InstallSkills(absPath)
}

// slugFromPath generates a slug from a directory path.
func slugFromPath(absPath string) string {
	base := filepath.Base(absPath)
	slug := strings.ToLower(base)
	slug = strings.ReplaceAll(slug, " ", "-")
	return slug
}
