-- +goose Up

-- Everything here is additive: no existing table is altered or rebuilt, so the
-- upgrade cannot touch a stored task and an older binary keeps working against
-- the upgraded database.
--
-- None of the tables below declares a foreign key on tasks(id). Task ids are
-- AUTOINCREMENT and never reused, and keeping the rows of a deleted task is
-- what lets a restore bring its notes, dependencies and revisions back.

-- Append-only work log. Agents used to keep it inside the description, which
-- meant rewriting the whole text to add one line.
CREATE TABLE task_notes (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id    INTEGER NOT NULL,
    author     TEXT NOT NULL DEFAULT '',
    body       TEXT NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_task_notes_task ON task_notes(task_id);

-- task_id cannot start until depends_on_id is done.
CREATE TABLE task_dependencies (
    task_id       INTEGER NOT NULL,
    depends_on_id INTEGER NOT NULL,
    created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (task_id, depends_on_id),
    CHECK (task_id != depends_on_id)
);
CREATE INDEX idx_task_dependencies_on ON task_dependencies(depends_on_id);

-- Which session is working on a task. Meaningful only while it is 'doing'.
CREATE TABLE task_claims (
    task_id    INTEGER PRIMARY KEY,
    owner      TEXT NOT NULL,
    claimed_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- The text a change replaced. Written by a trigger so no entry point can skip it.
CREATE TABLE task_revisions (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id     INTEGER NOT NULL,
    title       TEXT NOT NULL,
    description TEXT,
    replaced_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE INDEX idx_task_revisions_task ON task_revisions(task_id);

-- +goose StatementBegin
CREATE TRIGGER tasks_keep_revision AFTER UPDATE OF title, description ON tasks
WHEN OLD.title IS NOT NEW.title OR OLD.description IS NOT NEW.description
BEGIN
    INSERT INTO task_revisions (task_id, title, description)
    VALUES (OLD.id, OLD.title, OLD.description);
END;
-- +goose StatementEnd

-- Deleted tasks, whole. Also covers children removed by the parent's cascade.
CREATE TABLE task_trash (
    id           INTEGER PRIMARY KEY,
    type         TEXT NOT NULL,
    title        TEXT NOT NULL,
    description  TEXT,
    status       TEXT NOT NULL,
    created_at   DATETIME NOT NULL,
    updated_at   DATETIME NOT NULL,
    completed_at DATETIME,
    created_by   INTEGER NOT NULL,
    assigned_to  INTEGER,
    priority     INTEGER NOT NULL,
    source       TEXT NOT NULL,
    metadata     TEXT,
    category     TEXT,
    is_archived  INTEGER NOT NULL,
    phase        TEXT,
    parent_id    INTEGER,
    child_order  INTEGER NOT NULL,
    deleted_at   DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- The existing history table cascades with its task, so its rows move here.
CREATE TABLE workflow_history_trash (
    id          INTEGER PRIMARY KEY,
    task_id     INTEGER NOT NULL,
    phase       TEXT NOT NULL,
    action      TEXT NOT NULL,
    action_type TEXT NOT NULL,
    output      TEXT NOT NULL,
    success     INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL,
    created_at  DATETIME NOT NULL
);
CREATE INDEX idx_workflow_history_trash_task ON workflow_history_trash(task_id);

-- +goose StatementBegin
CREATE TRIGGER tasks_keep_deleted BEFORE DELETE ON tasks
BEGIN
    INSERT OR REPLACE INTO task_trash (
        id, type, title, description, status, created_at, updated_at, completed_at,
        created_by, assigned_to, priority, source, metadata, category, is_archived,
        phase, parent_id, child_order
    ) VALUES (
        OLD.id, OLD.type, OLD.title, OLD.description, OLD.status, OLD.created_at,
        OLD.updated_at, OLD.completed_at, OLD.created_by, OLD.assigned_to, OLD.priority,
        OLD.source, OLD.metadata, OLD.category, OLD.is_archived, OLD.phase,
        OLD.parent_id, OLD.child_order
    );
    INSERT OR REPLACE INTO workflow_history_trash (
        id, task_id, phase, action, action_type, output, success, duration_ms, created_at
    )
    SELECT id, task_id, phase, action, action_type, output, success, duration_ms, created_at
    FROM workflow_history WHERE task_id = OLD.id;
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS tasks_keep_deleted;
DROP TRIGGER IF EXISTS tasks_keep_revision;
DROP TABLE IF EXISTS workflow_history_trash;
DROP TABLE IF EXISTS task_trash;
DROP TABLE IF EXISTS task_revisions;
DROP TABLE IF EXISTS task_claims;
DROP TABLE IF EXISTS task_dependencies;
DROP TABLE IF EXISTS task_notes;
