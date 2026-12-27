package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tomas-chudjak/kleidi-task/internal/db/generated"
)

// ClaimTTL is how long a claim protects a task without any activity on it. A
// session that crashed or was closed never releases its claims, so they expire.
const ClaimTTL = 2 * time.Hour

// AddNote appends an entry to the task's work log.
func (s *TaskService) AddNote(ctx context.Context, id int64, author, body string) (Note, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return Note{}, fmt.Errorf("%w: note is empty", ErrInvalidInput)
	}
	var note Note
	err := s.inTx(ctx, func(q *generated.Queries) error {
		if _, err := getTaskRow(ctx, q, id); err != nil {
			return err
		}
		row, err := q.InsertTaskNote(ctx, generated.InsertTaskNoteParams{TaskID: id, Author: author, Body: body})
		if err != nil {
			return fmt.Errorf("adding note to task %d: %w", id, err)
		}
		note = noteFromRow(row)
		// Progress on a task is a change of the task: it keeps the claim alive and
		// the task from looking forgotten.
		if err := q.TouchTask(ctx, id); err != nil {
			return fmt.Errorf("updating task %d: %w", id, err)
		}
		return nil
	})
	return note, err
}

// Notes returns the work log of a task, oldest first.
func (s *TaskService) Notes(ctx context.Context, id int64) ([]Note, error) {
	rows, err := s.queries.ListTaskNotes(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("listing notes of task %d: %w", id, err)
	}
	notes := make([]Note, len(rows))
	for i, r := range rows {
		notes[i] = noteFromRow(r)
	}
	return notes, nil
}

// AddDependencies records that a task cannot start until the others are done.
// Either all of them are added or none.
func (s *TaskService) AddDependencies(ctx context.Context, id int64, dependsOn []int64) (Task, error) {
	if len(dependsOn) == 0 {
		return Task{}, fmt.Errorf("%w: no dependency given", ErrInvalidInput)
	}
	err := s.inTx(ctx, func(q *generated.Queries) error {
		task, err := getTaskRow(ctx, q, id)
		if err != nil {
			return err
		}
		if err := rejectRoadmap(task, "given dependencies"); err != nil {
			return err
		}
		edges, err := q.ListDependencyEdges(ctx)
		if err != nil {
			return fmt.Errorf("reading dependencies: %w", err)
		}
		families, err := q.ListParentEdges(ctx)
		if err != nil {
			return fmt.Errorf("reading parents: %w", err)
		}
		graph := make(waitGraph)
		for _, e := range edges {
			graph.add(startOf(e.TaskID), finishOf(e.DependsOnID))
		}
		for _, f := range families {
			// A parent finishes after its children, and they start only when the
			// parent itself is not blocked.
			graph.add(finishOf(f.ParentID.Int64), finishOf(f.ID))
			graph.add(startOf(f.ID), startOf(f.ParentID.Int64))
		}

		for _, dep := range dependsOn {
			if dep == id {
				return fmt.Errorf("%w: task #%d cannot depend on itself", ErrInvalidInput, id)
			}
			other, err := getTaskRow(ctx, q, dep)
			if err != nil {
				return err
			}
			if err := rejectRoadmap(other, "a dependency"); err != nil {
				return err
			}
			// A parent already waits for its children, so a dependency between
			// the two would leave both stuck.
			if task.ParentID.Int64 == dep || other.ParentID.Int64 == id {
				return fmt.Errorf("%w: #%d and #%d are parent and child, which already orders them", ErrInvalidInput, id, dep)
			}
			if path := graph.path(finishOf(dep), startOf(id)); path != nil {
				return fmt.Errorf("%w: #%d cannot depend on #%d, it would close a cycle (%s)", ErrInvalidInput, id, dep, formatPath(append([]int64{id}, path...)))
			}
			if err := q.AddDependency(ctx, generated.AddDependencyParams{TaskID: id, DependsOnID: dep}); err != nil {
				return fmt.Errorf("adding dependency: %w", err)
			}
			graph.add(startOf(id), finishOf(dep))
		}
		return nil
	})
	if err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// RemoveDependencies removes dependencies from a task. Either all of them are
// removed or none.
func (s *TaskService) RemoveDependencies(ctx context.Context, id int64, dependsOn []int64) (Task, error) {
	err := s.inTx(ctx, func(q *generated.Queries) error {
		for _, dep := range dependsOn {
			n, err := q.RemoveDependency(ctx, generated.RemoveDependencyParams{TaskID: id, DependsOnID: dep})
			if err != nil {
				return fmt.Errorf("removing dependency: %w", err)
			}
			if n == 0 {
				return fmt.Errorf("dependency of #%d on #%d: %w", id, dep, ErrNotFound)
			}
		}
		return nil
	})
	if err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// UnblockedBy returns the open tasks that were waiting for the given task and
// have nothing left to wait for.
func (s *TaskService) UnblockedBy(ctx context.Context, id int64) ([]Task, error) {
	rows, err := s.queries.ListDependents(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("listing dependents of task %d: %w", id, err)
	}
	tasks := tasksFromRows(rows)
	s.attachRelations(ctx, tasks)
	return slices.DeleteFunc(tasks, func(t Task) bool {
		return t.Status == StatusDone || len(t.BlockedBy) > 0
	}), nil
}

// ClaimOptions narrows Claim, ClaimNext and Ready.
type ClaimOptions struct {
	// Owner identifies the session. Required for claiming.
	Owner string
	// Force takes over a claim another session still holds.
	Force bool
	// Type and Category filter which tasks are ready; both accept a comma-separated list.
	Type     string
	Category string
}

// Claim assigns a task to a session and moves it to doing. Of several sessions
// claiming the same task, one succeeds.
func (s *TaskService) Claim(ctx context.Context, id int64, opts ClaimOptions) (Task, error) {
	err := s.inTx(ctx, func(q *generated.Queries) error {
		row, err := getTaskRow(ctx, q, id)
		if err != nil {
			return err
		}
		return claimTx(ctx, q, row, opts)
	})
	if err != nil {
		return Task{}, err
	}
	return s.afterClaim(ctx, id)
}

// Ready returns the tasks that can be started now: highest priority first,
// oldest first within a priority. Blocked tasks are skipped, and so are parents
// whose children carry the work.
func (s *TaskService) Ready(ctx context.Context, limit int64, opts ClaimOptions) ([]Task, error) {
	rows, err := s.queries.ReadyTasks(ctx, readyParams(limit, opts))
	if err != nil {
		return nil, fmt.Errorf("finding ready tasks: %w", err)
	}
	tasks := tasksFromRows(rows)
	s.attachRelations(ctx, tasks)
	return tasks, nil
}

// ClaimNext claims the first ready task. Finding and claiming are one step, so
// two sessions never receive the same task. ok is false when nothing is ready.
func (s *TaskService) ClaimNext(ctx context.Context, opts ClaimOptions) (task Task, ok bool, err error) {
	var id int64
	err = s.inTx(ctx, func(q *generated.Queries) error {
		rows, err := q.ReadyTasks(ctx, readyParams(1, opts))
		if err != nil {
			return fmt.Errorf("finding next task: %w", err)
		}
		if len(rows) == 0 {
			return nil
		}
		id = rows[0].ID
		return claimTx(ctx, q, rows[0], opts)
	})
	if err != nil || id == 0 {
		return Task{}, false, err
	}
	task, err = s.afterClaim(ctx, id)
	return task, err == nil, err
}

func readyParams(limit int64, opts ClaimOptions) generated.ReadyTasksParams {
	params := generated.ReadyTasksParams{Lim: limit}
	if opts.Type != "" {
		params.Type = opts.Type
	}
	if opts.Category != "" {
		params.Category = opts.Category
	}
	return params
}

func claimTx(ctx context.Context, q *generated.Queries, row generated.Task, opts ClaimOptions) error {
	if opts.Owner == "" {
		return fmt.Errorf("%w: claiming needs an owner", ErrInvalidInput)
	}
	if err := rejectRoadmap(row, "worked on directly"); err != nil {
		return err
	}
	if row.Status == string(StatusDone) {
		return fmt.Errorf("%w: task #%d is already done", ErrInvalidInput, row.ID)
	}

	blockers, err := q.ListOpenBlockers(ctx)
	if err != nil {
		return fmt.Errorf("reading dependencies: %w", err)
	}
	var open []int64
	for _, b := range blockers {
		if b.TaskID == row.ID {
			open = append(open, b.DependsOnID)
		}
	}
	if len(open) > 0 && !opts.Force {
		return fmt.Errorf("%w: task #%d is blocked by %s", ErrConflict, row.ID, FormatIDs(open))
	}

	if row.Status == string(StatusDoing) && !opts.Force {
		claim, err := q.GetClaim(ctx, row.ID)
		if err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("reading claim: %w", err)
		}
		if err == nil && claim.Owner != opts.Owner {
			if idle := time.Since(lastActivity(row, claim)); idle < ClaimTTL {
				return fmt.Errorf("%w: task #%d is being worked on by %s (last activity %s ago) — pick another task, or force the claim if that session is gone",
					ErrConflict, row.ID, claim.Owner, idle.Round(time.Minute))
			}
		}
	}

	phase, err := phaseFor(ctx, q, row.Type, StatusDoing, row.Phase.String)
	if err != nil {
		return err
	}
	if err := q.SetTaskPhase(ctx, generated.SetTaskPhaseParams{Phase: phase, Status: string(StatusDoing), ID: row.ID}); err != nil {
		return fmt.Errorf("starting task %d: %w", row.ID, err)
	}
	if err := q.SetClaim(ctx, generated.SetClaimParams{TaskID: row.ID, Owner: opts.Owner}); err != nil {
		return fmt.Errorf("claiming task %d: %w", row.ID, err)
	}
	return nil
}

// claimIfFree claims a task that is being started, unless another session holds
// it or it is blocked. The caller compares ClaimedBy to learn the outcome.
func claimIfFree(ctx context.Context, q *generated.Queries, row generated.Task, owner string) error {
	if owner == "" {
		return nil
	}
	if row.Status == string(StatusDone) {
		row.Status = string(StatusTodo) // reopened
	}
	err := claimTx(ctx, q, row, ClaimOptions{Owner: owner})
	if errors.Is(err, ErrConflict) {
		return nil
	}
	return err
}

// lastActivity is the latest sign of work on a claimed task. Notes count too,
// they touch the task.
func lastActivity(row generated.Task, claim generated.TaskClaim) time.Time {
	if row.UpdatedAt.After(claim.ClaimedAt) {
		return row.UpdatedAt
	}
	return claim.ClaimedAt
}

func (s *TaskService) afterClaim(ctx context.Context, id int64) (Task, error) {
	task, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	return task, nil
}

// Detail returns a task with its relations and work log.
func (s *TaskService) Detail(ctx context.Context, id int64) (TaskDetail, error) {
	task, err := s.Get(ctx, id)
	if err != nil {
		return TaskDetail{}, err
	}
	detail := TaskDetail{Task: task}

	deps, err := s.queries.ListDependencies(ctx, id)
	if err != nil {
		return TaskDetail{}, fmt.Errorf("listing dependencies of task %d: %w", id, err)
	}
	detail.DependsOn = tasksFromRows(deps)

	dependents, err := s.queries.ListDependents(ctx, id)
	if err != nil {
		return TaskDetail{}, fmt.Errorf("listing dependents of task %d: %w", id, err)
	}
	detail.Blocks = tasksFromRows(dependents)

	if detail.Children, err = s.Children(ctx, id); err != nil {
		return TaskDetail{}, err
	}
	if detail.Notes, err = s.Notes(ctx, id); err != nil {
		return TaskDetail{}, err
	}
	return detail, nil
}

// Revisions returns the replaced texts of a task, oldest first.
func (s *TaskService) Revisions(ctx context.Context, id int64) ([]Revision, error) {
	rows, err := s.queries.ListRevisions(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("listing revisions of task %d: %w", id, err)
	}
	revisions := make([]Revision, len(rows))
	for i, r := range rows {
		revisions[i] = Revision{
			Version:     int64(i) + 1,
			Title:       r.Title,
			Description: r.Description.String,
			ReplacedAt:  r.ReplacedAt,
		}
	}
	return revisions, nil
}

// Revert puts back an earlier title and description. The text it replaces
// becomes a revision itself, so a revert can be reverted.
func (s *TaskService) Revert(ctx context.Context, id, version int64) (Task, error) {
	if _, err := s.Get(ctx, id); err != nil {
		return Task{}, err
	}
	revisions, err := s.Revisions(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if version < 1 || version > int64(len(revisions)) {
		return Task{}, fmt.Errorf("version %d of task #%d: %w", version, id, ErrNotFound)
	}
	r := revisions[version-1]
	return s.Update(ctx, id, UpdateTaskInput{Title: &r.Title, Description: &r.Description})
}

// Deleted returns the tasks that can be restored, latest first.
func (s *TaskService) Deleted(ctx context.Context) ([]DeletedTask, error) {
	rows, err := s.queries.ListTrash(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing deleted tasks: %w", err)
	}
	tasks := make([]DeletedTask, len(rows))
	for i, r := range rows {
		tasks[i] = DeletedTask{ID: r.ID, Type: TaskType(r.Type), Title: r.Title, Status: TaskStatus(r.Status), DeletedAt: r.DeletedAt}
	}
	return tasks, nil
}

// Restore brings back a deleted task under its original id, with its notes,
// dependencies, revisions and history, together with the children that were
// deleted along with it.
func (s *TaskService) Restore(ctx context.Context, id int64) (Task, error) {
	err := s.inTx(ctx, func(q *generated.Queries) error {
		parent, err := q.DeletedParent(ctx, id)
		if err == nil {
			return fmt.Errorf("%w: #%d is a child of #%d, which is deleted too — restore #%d first", ErrInvalidInput, id, parent, parent)
		}
		if err != sql.ErrNoRows {
			return fmt.Errorf("reading deleted task %d: %w", id, err)
		}
		children, err := q.ListDeletedChildren(ctx, id)
		if err != nil {
			return fmt.Errorf("reading deleted children of %d: %w", id, err)
		}
		ids := append([]int64{id}, children...)
		n, err := q.RestoreFromTrash(ctx, id)
		if err != nil {
			return fmt.Errorf("restoring task %d: %w", id, err)
		}
		if n == 0 {
			return fmt.Errorf("deleted task %d: %w", id, ErrNotFound)
		}
		for _, id := range ids[1:] {
			if _, err := q.RestoreFromTrash(ctx, id); err != nil {
				return fmt.Errorf("restoring child %d: %w", id, err)
			}
		}
		for _, id := range ids {
			if err := q.RestoreHistory(ctx, id); err != nil {
				return fmt.Errorf("restoring history of task %d: %w", id, err)
			}
			if err := q.DeleteHistoryFromTrash(ctx, id); err != nil {
				return fmt.Errorf("restoring history of task %d: %w", id, err)
			}
			if err := q.DeleteFromTrash(ctx, id); err != nil {
				return fmt.Errorf("restoring task %d: %w", id, err)
			}
		}
		return nil
	})
	if err != nil {
		return Task{}, err
	}
	task, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	return task, nil
}

// attachRelations fills the fields that live outside the tasks table: child
// progress, open blockers and the current claim. One query each covers the
// whole page. The data only decorates the rows, so a failure costs the
// decoration and not the list.
func (s *TaskService) attachRelations(ctx context.Context, tasks []Task) {
	if len(tasks) == 0 {
		return
	}
	s.attachChildProgress(ctx, tasks)

	index := make(map[int64]*Task, len(tasks))
	for i := range tasks {
		index[tasks[i].ID] = &tasks[i]
	}
	if blockers, err := s.queries.ListOpenBlockers(ctx); err == nil {
		for _, b := range blockers {
			if t := index[b.TaskID]; t != nil {
				t.BlockedBy = append(t.BlockedBy, b.DependsOnID)
			}
		}
	}
	if items, err := s.queries.ListRoadmapIDs(ctx); err == nil && len(items) > 0 {
		for i := range tasks {
			if p := tasks[i].ParentID; p != nil && slices.Contains(items, *p) {
				tasks[i].RoadmapID = *p
			}
		}
	}
	if claims, err := s.queries.ListActiveClaims(ctx); err == nil {
		for _, c := range claims {
			if t := index[c.TaskID]; t != nil {
				t.ClaimedBy = c.Owner
				t.ClaimedAt = &c.ClaimedAt
			}
		}
	}
}

// waitGraph says what has to happen before what. Starting and finishing a task
// are separate steps, because a parent waits for its children in one and they
// wait for its blockers in the other.
type waitGraph map[step][]step

type step struct {
	task   int64
	finish bool
}

func startOf(id int64) step  { return step{task: id} }
func finishOf(id int64) step { return step{task: id, finish: true} }

func (g waitGraph) add(from, to step) { g[from] = append(g[from], to) }

// path returns the tasks on the way from one step to another, both ends
// included, or nil when the first does not wait for the second.
func (g waitGraph) path(from, to step) []int64 {
	visited := make(map[step]bool)
	var walk func(step) []int64
	walk = func(n step) []int64 {
		if n == to {
			return []int64{n.task}
		}
		if visited[n] {
			return nil
		}
		visited[n] = true
		next := g[n]
		if n.finish {
			next = append([]step{startOf(n.task)}, next...) // a task starts before it finishes
		}
		for _, m := range next {
			rest := walk(m)
			if rest == nil {
				continue
			}
			if rest[0] == n.task {
				return rest
			}
			return append([]int64{n.task}, rest...)
		}
		return nil
	}
	return walk(from)
}

func formatPath(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("#%d", id)
	}
	return strings.Join(parts, " → ")
}

// FormatIDs renders task ids for messages: "#3, #7".
func FormatIDs(ids []int64) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprintf("#%d", id)
	}
	return strings.Join(parts, ", ")
}

func tasksFromRows(rows []generated.Task) []Task {
	tasks := make([]Task, len(rows))
	for i, r := range rows {
		tasks[i] = taskFromRow(r)
	}
	return tasks
}

func noteFromRow(r generated.TaskNote) Note {
	return Note{ID: r.ID, TaskID: r.TaskID, Author: r.Author, Body: r.Body, CreatedAt: r.CreatedAt}
}
