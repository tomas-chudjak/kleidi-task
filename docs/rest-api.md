---
title: REST API
weight: 4
---

The REST API is available when `klt serve` is running. All endpoints are prefixed with `/api/v1`.

Base URL: `http://localhost:7842/api/v1`

## Authentication

If Basic Auth is enabled (users with passwords exist), all API requests require credentials:

```bash
curl -u username:password http://localhost:7842/api/v1/projects
```

When no users are configured, the API is open access.

Requests that a browser sends from another website are rejected with `403`, and so are requests for a foreign host name while the server listens on localhost only. Behind a reverse proxy, name its host with `klt serve --allowed-host tasks.example.com`.

## Projects

### List projects

```bash
curl http://localhost:7842/api/v1/projects
```

Response:

```json
[
  {
    "id": 1,
    "slug": "kleidi-task",
    "name": "kleidi-task",
    "path": "/root/projects/kleidi-task",
    "cached_todo_count": 3,
    "cached_doing_count": 1,
    "cached_total_count": 42
  }
]
```

### Get project

```bash
curl http://localhost:7842/api/v1/projects/kleidi-task
```

### Get project stats

```bash
curl http://localhost:7842/api/v1/projects/kleidi-task/stats
```

Response:

```json
{
  "todo": 3,
  "doing": 1,
  "done": 38,
  "bugs_open": 0
}
```

## Tasks

### List tasks

```bash
curl http://localhost:7842/api/v1/projects/kleidi-task/tasks
```

Query parameters:

| Parameter | Description | Example |
|-----------|-------------|---------|
| `status` | Filter by status | `todo`, `doing`, `done` |
| `type` | Filter by type | `task`, `bug`, `feature` |
| `limit` | Max results (default 50) | `100` |
| `offset` | Pagination offset | `50` |
| `min_priority` | Minimum priority | `3` |
| `created_after` | ISO 8601 date | `2026-04-01` |
| `created_before` | ISO 8601 date | `2026-04-30` |

Example with filters:

```bash
curl "http://localhost:7842/api/v1/projects/kleidi-task/tasks?status=todo&type=bug&limit=10"
```

Response:

```json
{
  "tasks": [
    {
      "id": 42,
      "type": "bug",
      "title": "Login fails on Firefox",
      "description": "Steps to reproduce...",
      "status": "todo",
      "priority": 5,
      "category": "frontend",
      "phase": "",
      "is_archived": false,
      "source": "mcp",
      "created_at": "2026-04-28T10:00:00Z",
      "updated_at": "2026-04-28T10:00:00Z",
      "created_by": 1
    }
  ],
  "total": 1,
  "limit": 10,
  "offset": 0,
  "total_pages": 1,
  "page": 1
}
```

### Create task

```bash
curl -X POST http://localhost:7842/api/v1/projects/kleidi-task/tasks \
  -H "Content-Type: application/json" \
  -d '{"title": "Fix login bug", "type": "bug", "priority": 5}'
```

### Get task

```bash
curl http://localhost:7842/api/v1/projects/kleidi-task/tasks/42
```

### Update task

```bash
curl -X PATCH http://localhost:7842/api/v1/projects/kleidi-task/tasks/42 \
  -H "Content-Type: application/json" \
  -d '{"status": "doing", "priority": 8}'
```

All fields are optional — only provided fields are updated.

The body may also contain `section` (`{"heading": "Design", "content": "..."}`) to replace one section of the description, and `expected_version`: the `version` the edit is based on. If the text has changed since, the response is `409`.

### Work on a task

| Request | Body | Purpose |
|---|---|---|
| `GET /projects/{slug}/next` | | Tasks that can be started now, best first |
| `POST /projects/{slug}/tasks/{id}/claim` | `{"owner": "ci", "force": false}` | Take a task; `409` when it is blocked or taken |
| `GET /projects/{slug}/tasks/{id}/notes` | | Work log |
| `POST /projects/{slug}/tasks/{id}/notes` | `{"author": "ci", "body": "..."}` | Append to the work log |
| `POST /projects/{slug}/tasks/{id}/dependencies` | `{"depends_on": [3, 4]}` | Make the task wait for others |
| `DELETE /projects/{slug}/tasks/{id}/dependencies/{dependsOn}` | | Remove a dependency |

### Delete task

```bash
curl -X DELETE http://localhost:7842/api/v1/projects/kleidi-task/tasks/42
```

### Complete task

```bash
curl -X POST http://localhost:7842/api/v1/projects/kleidi-task/tasks/42/complete

# with a closing note for the work log
curl -X POST http://localhost:7842/api/v1/projects/kleidi-task/tasks/42/complete \
  -H "Content-Type: application/json" \
  -d '{"note": "Fixed in abc123, tests pass", "author": "ci"}'
```

### Archive / Unarchive task

```bash
curl -X POST http://localhost:7842/api/v1/projects/kleidi-task/tasks/42/archive
curl -X POST http://localhost:7842/api/v1/projects/kleidi-task/tasks/42/unarchive
```

## System

### Health check

```bash
curl http://localhost:7842/api/v1/health
```

### Version

```bash
curl http://localhost:7842/api/v1/version
```
