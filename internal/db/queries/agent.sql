-- name: InsertTaskNote :one
INSERT INTO task_notes (task_id, author, body) VALUES (?, ?, ?) RETURNING *;

-- name: ListTaskNotes :many
SELECT * FROM task_notes WHERE task_id = ? ORDER BY id ASC;

-- name: AddDependency :exec
INSERT OR IGNORE INTO task_dependencies (task_id, depends_on_id) VALUES (?, ?);

-- name: RemoveDependency :execrows
DELETE FROM task_dependencies WHERE task_id = ? AND depends_on_id = ?;

-- name: ListDependencyEdges :many
SELECT task_id, depends_on_id FROM task_dependencies;

-- name: ListOpenBlockers :many
-- A child is blocked by whatever blocks its parent.
SELECT DISTINCT t.id AS task_id, d.depends_on_id
FROM tasks t
JOIN task_dependencies d ON d.task_id IN (t.id, t.parent_id)
JOIN tasks b ON b.id = d.depends_on_id
WHERE b.status != 'done'
ORDER BY t.id, d.depends_on_id;

-- name: ListDependencies :many
SELECT tasks.* FROM tasks
JOIN task_dependencies d ON d.depends_on_id = tasks.id
WHERE d.task_id = ?
ORDER BY tasks.id;

-- name: ListDependents :many
SELECT tasks.* FROM tasks
JOIN task_dependencies d ON d.task_id = tasks.id
WHERE d.depends_on_id = ?
ORDER BY tasks.id;

-- name: GetClaim :one
SELECT * FROM task_claims WHERE task_id = ?;

-- name: ListActiveClaims :many
SELECT c.* FROM task_claims c
JOIN tasks t ON t.id = c.task_id
WHERE t.status = 'doing';

-- name: SetClaim :exec
INSERT INTO task_claims (task_id, owner, claimed_at) VALUES (?, ?, CURRENT_TIMESTAMP)
ON CONFLICT(task_id) DO UPDATE SET owner = excluded.owner, claimed_at = excluded.claimed_at;

-- name: DeleteClaim :exec
DELETE FROM task_claims WHERE task_id = ?;

-- name: ReadyTasks :many
SELECT * FROM tasks
WHERE is_archived = 0
  AND status = 'todo'
  AND type != 'roadmap'
  AND (sqlc.narg('type') IS NULL OR instr(',' || sqlc.narg('type') || ',', ',' || type || ',') > 0)
  AND (sqlc.narg('category') IS NULL OR instr(',' || sqlc.narg('category') || ',', ',' || category || ',') > 0)
  AND NOT EXISTS (
      SELECT 1 FROM task_dependencies d JOIN tasks b ON b.id = d.depends_on_id
      WHERE (d.task_id = tasks.id OR d.task_id = tasks.parent_id) AND b.status != 'done')
  AND NOT EXISTS (
      SELECT 1 FROM tasks c WHERE c.parent_id = tasks.id AND c.status != 'done')
ORDER BY priority DESC, created_at ASC, id ASC
LIMIT sqlc.arg('lim');

-- name: CountRevisions :one
SELECT COUNT(*) FROM task_revisions WHERE task_id = ?;

-- name: ListRevisions :many
SELECT * FROM task_revisions WHERE task_id = ? ORDER BY id ASC;

-- name: ListTrash :many
SELECT * FROM task_trash ORDER BY deleted_at DESC, id DESC;

-- name: RestoreFromTrash :execrows
INSERT INTO tasks (
    id, type, title, description, status, created_at, updated_at, completed_at,
    created_by, assigned_to, priority, source, metadata, category, is_archived,
    phase, parent_id, child_order
)
SELECT tr.id, tr.type, tr.title, tr.description, tr.status, tr.created_at, tr.updated_at,
       tr.completed_at, tr.created_by, tr.assigned_to, tr.priority, tr.source, tr.metadata,
       tr.category, tr.is_archived, tr.phase,
       CASE WHEN EXISTS (SELECT 1 FROM tasks p WHERE p.id = tr.parent_id) THEN tr.parent_id END,
       tr.child_order
FROM task_trash tr WHERE tr.id = ?;

-- name: DeleteFromTrash :exec
DELETE FROM task_trash WHERE id = ?;

-- name: DeletedParent :one
SELECT p.id FROM task_trash c JOIN task_trash p ON p.id = c.parent_id WHERE c.id = ?;

-- name: ListDeletedChildren :many
-- Only those removed together with the parent, not ones deleted earlier.
SELECT c.id FROM task_trash c
JOIN task_trash p ON p.id = c.parent_id AND p.deleted_at = c.deleted_at
WHERE p.id = ?
ORDER BY c.child_order, c.id;

-- name: RestoreHistory :exec
INSERT OR IGNORE INTO workflow_history (id, task_id, phase, action, action_type, output, success, duration_ms, created_at)
SELECT h.id, h.task_id, h.phase, h.action, h.action_type, h.output, h.success, h.duration_ms, h.created_at
FROM workflow_history_trash h WHERE h.task_id = ?;

-- name: DeleteHistoryFromTrash :exec
DELETE FROM workflow_history_trash WHERE task_id = ?;

-- name: TouchTask :exec
UPDATE tasks SET updated_at = CURRENT_TIMESTAMP WHERE id = ?;

-- name: ListParentEdges :many
SELECT id, parent_id FROM tasks WHERE parent_id IS NOT NULL;
