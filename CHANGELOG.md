# Changelog

All notable changes to kleidi-task are documented in this file.

Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

## [0.3.0] - 2026-12-27

After upgrading, restart running MCP clients. Processes of an older version keep working, but
show roadmap items as ordinary tasks. The database schema does not change.

### Added

- Roadmap: high-level goals and ideas above the task list, in the terminal, over MCP and in the web UI.
  `klt roadmap` with `add`, `plan`, `link`, `unlink` and `close`; `roadmap_add` and the `roadmap`
  parameter of `task_create` and `task_update` over MCP. Only the user closes an item
- `task_complete` takes a `note`, stored together with the completion; also `klt done --note` and the REST endpoint
- Claiming a task lists all workflow phases ahead with their instructions
- `task_create` and `task_update` name the existing categories when the given one is new to the project

### Changed

- Finishing a task over MCP checks that the phase output sections are filled in and that the task has a
  note. `template_enforcement` decides: `strict` rejects, `warn` names what is missing, `off` skips the check
- `category_list` includes the categories tasks use, with the number of tasks in each

### Removed

- Script hooks (`.tasks/hooks.json` and the Settings section). An existing file is left in place but no longer read
- `klt suggest` and `task_suggest`
- MCP resources (`tasks://`); the tools return the same data
- MCP tools `task_archive`, `task_unarchive`, `task_bulk_update`, `task_bulk_complete` and
  `project_stats_extended`, so each session loads fewer definitions. Archiving stays in the CLI,
  the REST API and the web UI

## [0.2.1] - 2026-12-14

### Security

- The description preview in the web UI ran HTML and scripts contained in a task. It is now sanitized with DOMPurify
- Built with Go 1.26.12, which fixes 33 known vulnerabilities in the standard library that klt could reach
- Updated `chi` and `golang.org/x/crypto` to versions without known vulnerabilities

### Fixed

- The Docker image failed to build because it used a newer `templ` than the project

## [0.2.0] - 2026-12-13

### Added

- Work log: `task_note` / `klt note` append notes that no later edit can overwrite
- Claims: `task_claim`, `task_next` / `klt claim`, `klt next` — parallel sessions never get the same task
- Dependencies: `task_depend` / `klt block` — a waiting task shows `[blocked by #n]`
- `klt brief` (session start digest), `klt overview` and `project_overview` (all projects)
- Verified backups: daily, and always before a schema migration; `klt doctor` checks data and backups
- Earlier texts of a task are kept (`klt revisions`), deleted tasks can be brought back (`klt restore`)
- `expected_version` rejects an edit based on outdated text; `section` edits one section of a description
- Linked git worktrees use the task database of the main checkout
- `klt serve --allowed-host` for a server behind a reverse proxy
- `klt export --path` exports a given project
- `klt project prune` forgets registered projects whose database is gone
- Packages for Linux, macOS and Windows on the GitHub releases page (`task release`)

### Changed

- MCP tools return text only. Clients that received structured content as well showed that JSON
  and dropped the text, including phase instructions and the task table
- Changing a status moves the workflow phase along with it
- An unknown status or task type is rejected with the list of valid ones

### Fixed

- Concurrent sessions no longer fail with `database is locked`
- A parent could be completed with open children through `task_update` or `task_advance`
- Tasks created in a directory without a project were silently stored in `~/.tasks`, the registry
  directory. `klt doctor` reports a database left there
- `klt import` stopped half way on an invalid task; now it imports everything or nothing
- Splitting a task creates all children or none
- `klt version` reports the real version for builds from source and `go install`
- Search failed on text such as `auth-flow`, `api/v1` or `C++`
- The total of a list filtered by category counted all tasks
- The web editor overwrote newer text when a page left open lost focus

### Security

- Any website could send requests to a running `klt serve`, and through script hooks run commands.
  Cross-origin requests and foreign host names are now rejected
- Web UI actions that change data require POST
- A server reachable from the network needs a user account before hooks can be created in the UI
- Docker Compose publishes the port on localhost only, and the image answers to `localhost` only;
  add `--allowed-host <name>` to serve another name

## [0.1.0] - 2026-04-30

Initial release.

### Added

**Core**
- Single Go binary with embedded assets (templates, CSS, JS)
- Per-project SQLite databases with global registry at `~/.tasks/registry.db`
- Service layer shared across all interfaces (CLI, MCP, REST API, Web UI)
- 4 built-in task types: task, bug, feature, hotfix
- Title prefix auto-detection (BUG:, FEAT:, FEATURE:, HOTFIX:, TODO:)
- Task priorities (higher number = more important)
- Full-text search with SQLite FTS5

**CLI**
- `klt init` — project initialization
- `klt add` — create tasks with type flags and prefix detection
- `klt list` — list tasks with status/type filters
- `klt show`, `klt done`, `klt update`, `klt delete` — task CRUD
- `klt advance` — advance task to next workflow phase
- `klt archive` / `klt unarchive` — archive management
- `klt suggest` — scan source code for TODO/FIXME/HACK/XXX comments
- `klt export` / `klt import` — JSON and Markdown formats
- `klt backup` — database backup
- `klt serve` — HTTP server with `--host` and `--port` flags
- `klt mcp` — MCP stdio server
- `klt user add` / `klt user list` — user management
- `klt project list` / `klt project stats` — project management
- `klt version` — version info

**MCP Server**
- stdio transport for Claude Desktop, Cursor, VS Code
- Tools: task_create, task_list, task_get, task_update, task_complete, task_delete, task_archive, task_unarchive, task_search, task_advance, task_history, task_suggest, task_bulk_update, task_bulk_complete
- Tools: project_list, project_current, project_stats, project_stats_extended, project_backup
- Tools: category_list, category_create
- Resources: tasks:// URI scheme for project and task data

**REST API**
- Full CRUD for tasks and projects under `/api/v1`
- Project stats endpoint
- Task filtering with status, type, priority, date range, pagination
- Health check and version endpoints

**Web UI**
- Dashboard with project overview and live statistics
- Project view with task table, inline editing, and sidebar creation form
- Kanban board with SortableJS drag-and-drop
- Task detail page with markdown editor (EasyMDE)
- Multi-select filters for status, type, and category
- Date range and priority filtering with collapsible panel
- Pagination with page navigation
- Vim-like keyboard shortcuts (j/k navigate, x complete, e edit, n new)
- Light/dark mode toggle
- Settings page: categories, configuration, workflows, templates, hooks
- Workflow editor with phase management, AI prompts, and trigger configuration
- Dedicated workflow history page per task

**Task Workflows**
- Phase-based workflows per task type
- Built-in workflows for task, bug, feature, and hotfix types
- Custom task types with configurable workflows, badge colors, and prefixes
- AI prompts per phase (returned via MCP for context-aware guidance)
- Before/after triggers (shell commands or built-in skills)
- Workflow history with execution output and duration tracking

**Categories and Templates**
- Custom categories with colors for organizing tasks
- Task templates with predefined type, priority, and description
- Template-based task creation in web UI

**Git Integration**
- Commit to task linking via message references (#ID, klt:ID, fixes #ID, etc.)
- Git activity displayed on task detail page

**Script Hooks**
- Shell hooks on task lifecycle events: create, complete, update, delete, archive
- Async execution with 30s timeout
- Task data via environment variables and stdin JSON
- Configuration in `.tasks/hooks.json`, manageable via Settings UI

**Infrastructure**
- Docker deployment with multi-stage Dockerfile and docker-compose.yml
- HTTP Basic Auth with bcrypt password hashing
- User management via CLI
- Database backup command
- Conversation/session linking for MCP-created tasks
- Project configuration: default priority, default type, auto-archive days

**VS Code Extension**
- Task sidebar with project tree view
- Status bar widget showing todo/doing counts
- Basic filtering (todo, doing, all)
- Expandable task details with description
- Actions: insert to terminal, open in browser, copy reference
- Basic Auth support via URL credentials
- Auto-refresh polling

**Developer Tools**
- Source code TODO/FIXME/HACK/XXX scanning with duplicate detection
- Claude skill (`claude-skill/SKILL.md`) with auto-parse title/description
- Taskfile for build orchestration (build, test, sqlc, templ, setup)
- goreleaser configuration for multi-platform releases
