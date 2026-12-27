---
title: CLI Reference
weight: 2
---

The `klt` command-line interface provides full task management from the terminal.

## Project commands

### klt init

Initialize a new project in the current directory. Creates `.tasks/` with a SQLite database.

```bash
klt init
klt init --name "My Project"
```

### klt project list

List all registered projects.

```bash
klt project list
```

### klt project stats

Show task statistics for the current project.

```bash
klt project stats
klt project stats my-project    # specific project by slug
```

## Task commands

### klt add

Create a new task. Type is detected from flags or title prefix.

```bash
klt add "Implement auth"                    # task (default)
klt add --bug "Login broken"                # bug
klt add --feature "Dark mode"               # feature
klt add --hotfix "Fix crash on start"       # hotfix

# Auto-detection from title prefix (prefix is stripped)
klt add "BUG: Login broken"                 # bug
klt add "FEAT: Dark mode"                   # feature
klt add "FEATURE: Dark mode"                # feature
klt add "HOTFIX: Fix crash"                 # hotfix
klt add "TODO: Refactor auth module"        # task
```

Flags:

| Flag | Description |
|------|-------------|
| `--bug` | Create as bug |
| `--feature` | Create as feature |
| `--hotfix` | Create as hotfix |
| `--description`, `-d` | Task description |
| `--priority`, `-p` | Priority (0 = default, higher = more important) |

### klt list

List tasks with optional filters.

```bash
klt list                          # all tasks
klt list --status todo            # only todo
klt list --status doing           # only in progress
klt list --type bug               # only bugs
klt list --status todo --type bug # combined filters
```

Flags:

| Flag | Description |
|------|-------------|
| `--status` | Filter by status: `todo`, `doing`, `done` |
| `--type` | Filter by type: `task`, `bug`, `feature`, `hotfix` |
| `--all` | Include all statuses |

### klt show

Show detailed information about a task.

```bash
klt show 42
```

### klt done

Mark a task as completed.

```bash
klt done 42
klt done 42 --note "Fixed in abc123, tests pass"
```

### klt update

Update task fields.

```bash
klt update 42 --title "New title"
klt update 42 --status doing
klt update 42 --priority 5
klt update 42 --description "Updated description"
```

Flags:

| Flag | Description |
|------|-------------|
| `--title` | New title |
| `--description`, `-d` | New description |
| `--status` | New status: `todo`, `doing`, `done` |
| `--priority`, `-p` | New priority |

### klt note

Append to a task's work log. Notes are never overwritten.

```bash
klt note 42 "Migration done, the API is next"
```

### klt next, klt claim

```bash
klt next                    # what can be started now, best first
klt next --claim            # take the first one
klt claim 42                # take a given one (--force to take it over)
```

A claim ends when the task is done or back in todo, and can be taken over after 2 hours without activity.

### klt block

```bash
klt block 42 40 41          # 42 waits until 40 and 41 are done
klt block 42 41 --remove
```

### klt revisions

```bash
klt revisions 42            # earlier titles and descriptions
klt revisions 42 --show 3
klt revisions 42 --restore 3
```

### klt restore

```bash
klt restore                 # list deleted tasks
klt restore 42
```

Children deleted together with their parent come back with it.

### klt brief, klt overview

`klt brief` prints a short digest of open work in the current project and nothing outside of one. `klt overview` covers all projects.

To give every Claude Code session the digest, add to `~/.claude/settings.json`:

```json
{
  "hooks": {
    "SessionStart": [
      { "hooks": [{ "type": "command", "command": "klt brief" }] }
    ]
  }
}
```

### klt delete

Delete a task and its children. `klt restore` brings them back.

```bash
klt delete 42
```

### klt advance

Advance a task to the next phase in its workflow.

```bash
klt advance 42
```

See [workflows.md](workflows.md) for details on phase-based workflows.

### klt archive / unarchive

Archive a completed task (removes from active views) or restore it.

```bash
klt archive 42
klt unarchive 42
```

## Roadmap

A roadmap item is a high-level goal or just an idea. Open items are shown above the task list, at most five. The tasks that fulfil an item are its steps.

```bash
klt roadmap                                  # all open items, --all includes closed ones
klt roadmap add "Public launch"              # an idea needs only a title
klt roadmap plan R90 "FEAT: landing page" "Write the announcement"
klt roadmap link R90 12 13                   # make existing tasks its steps
klt roadmap unlink 13
klt roadmap close R90                        # asks for confirmation
```

`R90` is the task ID 90, so `klt show 90` and `klt note 90 ...` work too. An item never closes by itself: when all steps are done it is marked `ready to close`, and you close it here or in the web UI. An item with steps cannot be deleted; unlink them first.

## Import / Export

### klt export

Export tasks from the current project.

```bash
klt export                    # JSON to stdout
klt export --format markdown  # Markdown to stdout
klt export > tasks.json       # save to file
```

### klt import

Import tasks from a file.

```bash
klt import tasks.json
klt import tasks.md --format markdown
```

## Server commands

### klt serve

Start the HTTP server with Web UI and REST API.

```bash
klt serve                        # localhost:7842
klt serve --port 8080            # custom port
klt serve --host 0.0.0.0        # bind to all interfaces (for Docker)
klt serve --allowed-host tasks.example.com  # behind a reverse proxy
```

### klt mcp

Start the MCP server (stdio transport) for AI assistant integration.

```bash
klt mcp
```

This is typically not run directly — it's configured as an MCP server in Claude Desktop, Cursor, or VS Code. See [mcp-usage.md](mcp-usage.md).

## User management

### klt user add

Create a new user. Enables HTTP Basic Auth on the server.

```bash
klt user add tomas
# Password for tomas: ****
```

### klt user list

List registered users.

```bash
klt user list
```

See [authentication.md](authentication.md) for details.

## Utility

### klt backup

Backup the current project's database.

```bash
klt backup
```

This is in addition to the automatic backups in `~/.tasks/backups/<project>-<hash>/`: one a day (the last 14 are kept) and one before every schema migration (always kept). To go back to one, close all sessions using the project and copy the file over `.tasks/tasks.db`, removing `tasks.db-wal` and `tasks.db-shm`.

### klt doctor

Check the data, backups and git status of every registered project. Reports only, changes nothing.

### klt project prune

List registered projects whose database no longer exists; `--yes` removes them from the registry. No file is deleted.

### klt version

Show the klt version.

```bash
klt version
```
