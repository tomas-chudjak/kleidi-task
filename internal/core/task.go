package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tomas-chudjak/kleidi-task/internal/db/generated"
)

// TaskService handles task business logic.
type TaskService struct {
	db        *sql.DB
	queries   *generated.Queries
	hooks     *HookService
	templates *TemplateService
	config    *ConfigService
	// customTypes are the types the config file adds to those with a workflow.
	customTypes []string
}

// NewTaskService creates a new TaskService with the given database connection.
func NewTaskService(db *sql.DB) *TaskService {
	return &TaskService{
		db:      db,
		queries: generated.New(db),
		config:  NewConfigService(db),
	}
}

// SetHooks sets the hook service for firing lifecycle hooks.
func (s *TaskService) SetHooks(hooks *HookService) {
	s.hooks = hooks
}

// SetTemplates sets the template service for enriching task descriptions on create.
func (s *TaskService) SetTemplates(templates *TemplateService) {
	s.templates = templates
}

// GetTemplateForType returns the template description for a task type, if available.
// Returns empty string if no template exists or templates are not configured.
func (s *TaskService) GetTemplateForType(ctx context.Context, taskType string) string {
	if s.templates == nil {
		return ""
	}
	tpl, err := s.templates.GetByType(ctx, taskType)
	if err != nil || tpl.Description == "" {
		return ""
	}
	return tpl.Description
}

// fireHook fires a hook event if a HookService is configured.
func (s *TaskService) fireHook(event HookEvent, task Task) {
	if s.hooks != nil {
		s.hooks.Fire(event, task)
	}
}

// isInteractiveSource reports whether the entry point is a human typing rather
// than a program. Interactive sources get the template skeleton filled in for
// them; the template-driven flow (fetch template, fill every section, create)
// is something only an AI client can actually follow.
func isInteractiveSource(src Source) bool {
	return src == SourceCLI || src == SourceUI
}

// applyTemplate fills an empty description with the template skeleton for
// interactive sources, then validates the description against the template's
// required sections according to the project's enforcement mode.
//
// A task type with no template is never constrained.
func (s *TaskService) applyTemplate(ctx context.Context, input *CreateTaskInput) error {
	if s.templates == nil {
		return nil
	}
	tmpl, err := s.templates.GetByType(ctx, string(input.Type))
	if err != nil || tmpl.Description == "" {
		return nil
	}

	if strings.TrimSpace(input.Description) == "" && isInteractiveSource(input.Source) {
		input.Description = tmpl.Description
	}

	mode := EnforcementWarn
	if s.config != nil {
		mode = s.config.EnforcementMode(ctx)
	}
	if mode == EnforcementOff {
		return nil
	}

	missing := MissingSections(input.Description, ParseSections(tmpl.Description))
	if len(missing) == 0 {
		return nil
	}

	if mode == EnforcementStrict && !isInteractiveSource(input.Source) {
		return fmt.Errorf(
			"%w: description is missing template sections: %s — call template_get(type=%q), fill every section with content from the task context, then pass the completed text as the description",
			ErrInvalidInput, strings.Join(missing, ", "), input.Type,
		)
	}

	slog.Warn("task description does not follow the template",
		"type", input.Type,
		"source", input.Source,
		"missing_sections", strings.Join(missing, ", "))
	return nil
}

// inTx runs fn in one transaction that holds the write lock from the start, so
// whatever fn reads is still true when it writes. fn must only use q: a query
// through the service would go to another connection and wait for this one.
func (s *TaskService) inTx(ctx context.Context, fn func(q *generated.Queries) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting transaction: %w", err)
	}
	defer tx.Rollback()
	if err := fn(s.queries.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing transaction: %w", err)
	}
	return nil
}

// prepareCreate validates the input and resolves it into insert parameters.
func (s *TaskService) prepareCreate(ctx context.Context, input CreateTaskInput) (generated.CreateTaskParams, error) {
	if strings.TrimSpace(input.Title) == "" {
		return generated.CreateTaskParams{}, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}
	if input.Source == "" {
		return generated.CreateTaskParams{}, fmt.Errorf("%w: source is required", ErrInvalidInput)
	}
	if input.Type == "" {
		input.Type = TypeTask
	}
	if err := s.validateType(ctx, s.queries, input.Type); err != nil {
		return generated.CreateTaskParams{}, err
	}
	if err := s.applyTemplate(ctx, &input); err != nil {
		return generated.CreateTaskParams{}, err
	}

	return generated.CreateTaskParams{
		Type:        string(input.Type),
		Title:       input.Title,
		Description: toNullString(input.Description),
		Status:      string(StatusTodo),
		Priority:    input.Priority,
		Source:      string(input.Source),
		CreatedBy:   userIDFromContext(ctx),
		Category:    toNullString(input.Category),
		Metadata:    serializeMetadata(input.ConversationID, input.SessionID),
	}, nil
}

// Create creates a new task.
func (s *TaskService) Create(ctx context.Context, input CreateTaskInput) (Task, error) {
	params, err := s.prepareCreate(ctx, input)
	if err != nil {
		return Task{}, err
	}
	row, err := s.queries.CreateTask(ctx, params)
	if err != nil {
		return Task{}, fmt.Errorf("creating task: %w", err)
	}

	task := taskFromRow(row)
	s.fireHook(EventTaskCreate, task)
	return task, nil
}

// Get returns a task by ID.
func (s *TaskService) Get(ctx context.Context, id int64) (Task, error) {
	row, err := s.queries.GetTask(ctx, id)
	if err != nil {
		if err == sql.ErrNoRows {
			return Task{}, fmt.Errorf("task %d: %w", id, ErrNotFound)
		}
		return Task{}, fmt.Errorf("getting task %d: %w", id, err)
	}
	tasks := []Task{taskFromRow(row)}
	s.attachRelations(ctx, tasks)
	revisions, err := s.queries.CountRevisions(ctx, id)
	if err != nil {
		return Task{}, fmt.Errorf("reading version of task %d: %w", id, err)
	}
	tasks[0].Version = revisions + 1
	return tasks[0], nil
}

// List returns tasks matching the given filter (backward-compatible, no pagination info).
func (s *TaskService) List(ctx context.Context, filter ListTasksFilter) ([]Task, error) {
	result, err := s.ListWithCount(ctx, filter)
	if err != nil {
		return nil, err
	}
	return result.Tasks, nil
}

// ListWithCount returns tasks with pagination metadata.
func (s *TaskService) ListWithCount(ctx context.Context, filter ListTasksFilter) (ListResult, error) {
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	params := s.buildFilterParams(filter)

	countParams := generated.CountTasksFilteredParams{
		Status:        params.Status,
		Type:          params.Type,
		Category:      params.Category,
		MinPriority:   params.MinPriority,
		CreatedAfter:  params.CreatedAfter,
		CreatedBefore: params.CreatedBefore,
	}

	total, err := s.queries.CountTasksFiltered(ctx, countParams)
	if err != nil {
		return ListResult{}, fmt.Errorf("counting tasks: %w", err)
	}

	rows, err := s.queries.ListTasksFiltered(ctx, params)
	if err != nil {
		return ListResult{}, fmt.Errorf("listing tasks: %w", err)
	}

	tasks := make([]Task, len(rows))
	for i, row := range rows {
		tasks[i] = taskFromRow(row)
	}
	s.attachRelations(ctx, tasks)

	totalPages := (total + filter.Limit - 1) / filter.Limit
	page := filter.Offset/filter.Limit + 1

	return ListResult{
		Tasks:      tasks,
		Total:      total,
		Limit:      filter.Limit,
		Offset:     filter.Offset,
		TotalPages: totalPages,
		Page:       page,
	}, nil
}

func (s *TaskService) buildFilterParams(filter ListTasksFilter) generated.ListTasksFilteredParams {
	params := generated.ListTasksFilteredParams{
		Lim: filter.Limit,
		Off: filter.Offset,
	}
	if filter.Status != "" {
		params.Status = filter.Status
	}
	if filter.Type != "" {
		params.Type = filter.Type
	}
	if filter.Category != "" {
		params.Category = filter.Category
	}
	if filter.MinPriority != nil {
		params.MinPriority = *filter.MinPriority
	}
	if filter.CreatedAfter != nil {
		params.CreatedAfter = *filter.CreatedAfter
	}
	if filter.CreatedBefore != nil {
		params.CreatedBefore = *filter.CreatedBefore
	}
	return params
}

// Update updates an existing task with partial input. A status change made here
// follows the same rules as Complete: there is no way around an open child, and
// the workflow phase moves along with the status.
func (s *TaskService) Update(ctx context.Context, id int64, input UpdateTaskInput) (Task, error) {
	if input.Description != nil && input.Section != nil {
		return Task{}, fmt.Errorf("%w: pass either a description or a section, not both", ErrInvalidInput)
	}
	if input.Title != nil && strings.TrimSpace(*input.Title) == "" {
		return Task{}, fmt.Errorf("%w: title cannot be empty", ErrInvalidInput)
	}
	if input.Status != nil {
		if err := validateStatus(*input.Status); err != nil {
			return Task{}, err
		}
	}

	var completed bool
	err := s.inTx(ctx, func(q *generated.Queries) error {
		existing, err := getTaskRow(ctx, q, id)
		if err != nil {
			return err
		}

		if input.ExpectedVersion != nil {
			revisions, err := q.CountRevisions(ctx, id)
			if err != nil {
				return fmt.Errorf("reading version of task %d: %w", id, err)
			}
			if current := revisions + 1; current != *input.ExpectedVersion {
				return fmt.Errorf("%w: task #%d is at version %d, not %d — someone changed its text; read it again and reapply your change",
					ErrConflict, id, current, *input.ExpectedVersion)
			}
		}

		params := generated.UpdateTaskParams{
			ID:          id,
			Title:       existing.Title,
			Description: existing.Description,
			Status:      existing.Status,
			Type:        existing.Type,
			Priority:    existing.Priority,
			Category:    existing.Category,
			Metadata:    existing.Metadata,
			Phase:       existing.Phase,
		}
		if input.Title != nil {
			params.Title = *input.Title
		}
		if input.Description != nil {
			params.Description = toNullString(*input.Description)
		}
		if input.Section != nil {
			heading := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(input.Section.Heading), "#"))
			if heading == "" || strings.ContainsAny(heading, "\r\n") {
				return fmt.Errorf("%w: section needs a one-line heading", ErrInvalidInput)
			}
			if input.Section.Content == nil {
				return fmt.Errorf("%w: no content given for section %q — pass an empty text to clear it on purpose", ErrInvalidInput, heading)
			}
			params.Description = toNullString(UpsertSection(existing.Description.String, heading, *input.Section.Content))
		}
		if input.Status != nil {
			params.Status = string(*input.Status)
		}
		if input.Type != nil && string(*input.Type) != existing.Type {
			if err := s.validateType(ctx, q, *input.Type); err != nil {
				return err
			}
			params.Type = string(*input.Type)
		}
		if input.Priority != nil {
			params.Priority = *input.Priority
		}
		if input.Category != nil {
			params.Category = toNullString(*input.Category)
		}

		if params.Status != existing.Status || params.Type != existing.Type {
			params.Phase, err = phaseFor(ctx, q, params.Type, TaskStatus(params.Status), existing.Phase.String)
			if err != nil {
				return err
			}
		}
		completed = params.Status == string(StatusDone) && existing.Status != string(StatusDone)
		if completed {
			if err := requireNoOpenChildren(ctx, q, id); err != nil {
				return err
			}
		}
		if params.Status != string(StatusDoing) {
			if err := q.DeleteClaim(ctx, id); err != nil {
				return fmt.Errorf("releasing claim: %w", err)
			}
		} else if input.Status != nil {
			// Before the update, which would count as activity of the current owner.
			if err := claimIfFree(ctx, q, existing, input.ClaimFor); err != nil {
				return err
			}
		}

		if _, err := q.UpdateTask(ctx, params); err != nil {
			return fmt.Errorf("updating task %d: %w", id, err)
		}
		return nil
	})
	if err != nil {
		return Task{}, err
	}

	// Read again: triggers set the timestamps after the update returned.
	task, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	s.fireHook(EventTaskUpdate, task)
	if completed {
		s.fireHook(EventTaskComplete, task)
	}
	return task, nil
}

// Complete marks a task as done.
func (s *TaskService) Complete(ctx context.Context, id int64) (Task, error) {
	err := s.inTx(ctx, func(q *generated.Queries) error {
		existing, err := getTaskRow(ctx, q, id)
		if err != nil {
			return err
		}
		if err := requireNoOpenChildren(ctx, q, id); err != nil {
			return err
		}
		phase, err := phaseFor(ctx, q, existing.Type, StatusDone, existing.Phase.String)
		if err != nil {
			return err
		}
		if _, err := q.CompleteTask(ctx, generated.CompleteTaskParams{Phase: phase, ID: id}); err != nil {
			return fmt.Errorf("completing task %d: %w", id, err)
		}
		return q.DeleteClaim(ctx, id)
	})
	if err != nil {
		return Task{}, err
	}

	task, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	s.fireHook(EventTaskComplete, task)
	return task, nil
}

// requireNoOpenChildren rejects completing a parent early. A parent is done when
// its children are; finishing it sooner would hide open work behind a
// finished-looking row.
func requireNoOpenChildren(ctx context.Context, q *generated.Queries, id int64) error {
	open, err := q.CountOpenChildren(ctx, sql.NullInt64{Int64: id, Valid: true})
	if err != nil {
		return fmt.Errorf("counting children of task %d: %w", id, err)
	}
	if open > 0 {
		return fmt.Errorf("%w (#%d has %d open) — complete them first", ErrHasOpenChildren, id, open)
	}
	return nil
}

func getTaskRow(ctx context.Context, q *generated.Queries, id int64) (generated.Task, error) {
	row, err := q.GetTask(ctx, id)
	if err == sql.ErrNoRows {
		return generated.Task{}, fmt.Errorf("task %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return generated.Task{}, fmt.Errorf("getting task %d: %w", id, err)
	}
	return row, nil
}

func validateStatus(status TaskStatus) error {
	switch status {
	case StatusTodo, StatusDoing, StatusDone:
		return nil
	}
	return fmt.Errorf("%w: unknown status %q (want todo, doing or done; a task waiting for another one is expressed as a dependency)", ErrInvalidInput, status)
}

// validateType accepts the types that have a workflow: the built-in ones and
// any custom type the project defined.
func (s *TaskService) validateType(ctx context.Context, q *generated.Queries, taskType TaskType) error {
	_, err := q.GetWorkflow(ctx, string(taskType))
	if err == nil {
		return nil
	}
	if err != sql.ErrNoRows {
		return fmt.Errorf("checking task type: %w", err)
	}
	if slices.Contains(s.customTypes, string(taskType)) {
		return nil
	}
	known := slices.Clone(s.customTypes)
	if rows, err := q.ListWorkflows(ctx); err == nil {
		for _, r := range rows {
			known = append(known, r.TaskType)
		}
	}
	return fmt.Errorf("%w: unknown task type %q (this project has: %s)", ErrInvalidInput, taskType, strings.Join(known, ", "))
}

// phaseFor returns the phase to store for a status, see phaseForStatus.
func phaseFor(ctx context.Context, q *generated.Queries, taskType string, status TaskStatus, current string) (sql.NullString, error) {
	wf, err := workflowDef(ctx, q, taskType)
	if err != nil {
		return sql.NullString{}, err
	}
	return toNullString(phaseForStatus(wf.Phases, status, current)), nil
}

// Delete removes a task and its children. They can be brought back with Restore.
func (s *TaskService) Delete(ctx context.Context, id int64) error {
	// Get the task first for hook data
	taskRow, err := s.queries.GetTask(ctx, id)
	if err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("task %d: %w", id, ErrNotFound)
		}
		return fmt.Errorf("getting task %d: %w", id, err)
	}

	if err := s.queries.DeleteTask(ctx, id); err != nil {
		return fmt.Errorf("deleting task %d: %w", id, err)
	}
	s.fireHook(EventTaskDelete, taskFromRow(taskRow))
	return nil
}

// Stats returns aggregate statistics.
func (s *TaskService) Stats(ctx context.Context) (ProjectStats, error) {
	counts, err := s.queries.CountTasksByStatus(ctx)
	if err != nil {
		return ProjectStats{}, fmt.Errorf("counting tasks: %w", err)
	}

	bugsOpen, err := s.queries.CountBugsOpen(ctx)
	if err != nil {
		return ProjectStats{}, fmt.Errorf("counting open bugs: %w", err)
	}

	stats := ProjectStats{BugsOpen: bugsOpen}
	for _, c := range counts {
		switch TaskStatus(c.Status) {
		case StatusTodo:
			stats.Todo = c.Count
		case StatusDoing:
			stats.Doing = c.Count
		case StatusDone:
			stats.Done = c.Count
		}
	}

	return stats, nil
}

// ExtendedStats returns detailed project statistics including velocity and type breakdown.
func (s *TaskService) ExtendedStats(ctx context.Context) (ExtendedStats, error) {
	basic, err := s.Stats(ctx)
	if err != nil {
		return ExtendedStats{}, err
	}

	weekAgo := sql.NullTime{Time: time.Now().AddDate(0, 0, -7), Valid: true}
	completedWeek, _ := s.queries.CountCompletedSince(ctx, weekAgo)

	typeRows, _ := s.queries.CountByType(ctx)
	var types []TypeCount
	var total int64
	for _, r := range typeRows {
		types = append(types, TypeCount{Type: TaskType(r.Type), Count: r.Count})
		total += r.Count
	}

	recentRows, _ := s.queries.RecentCompleted(ctx, 5)
	recent := make([]Task, len(recentRows))
	for i, r := range recentRows {
		recent[i] = taskFromRow(r)
	}

	return ExtendedStats{
		ProjectStats:      basic,
		CompletedThisWeek: completedWeek,
		TypeBreakdown:     types,
		RecentCompleted:   recent,
		Total:             total,
	}, nil
}

// Search performs full-text search across task titles and descriptions, then
// adds tasks whose notes contain the query.
//
// The query is tried as FTS5 syntax first, so operators and prefixes work. Plain
// text is often not valid FTS5 — "auth-flow", "api/v1", "C++" — and is then
// searched word by word instead.
func (s *TaskService) Search(ctx context.Context, query string, limit int64) ([]Task, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("%w: search query is required", ErrInvalidInput)
	}
	if limit <= 0 {
		limit = 20
	}

	ids, err := s.matchIDs(ctx, query, limit)
	if err != nil {
		quoted := quoteFTS(query)
		if quoted == "" {
			ids = nil
		} else if ids, err = s.matchIDs(ctx, quoted, limit); err != nil {
			return nil, fmt.Errorf("searching tasks: %w", err)
		}
	}

	noteIDs, err := s.queryIDs(ctx,
		`SELECT DISTINCT n.task_id FROM task_notes n
		 JOIN tasks t ON t.id = n.task_id
		 WHERE t.is_archived = 0 AND instr(lower(n.body), lower(?)) > 0
		 ORDER BY n.task_id DESC LIMIT ?`, query, limit)
	if err != nil {
		return nil, fmt.Errorf("searching notes: %w", err)
	}

	seen := make(map[int64]bool)
	tasks := []Task{}
	for _, id := range append(ids, noteIDs...) {
		if seen[id] || int64(len(tasks)) >= limit {
			continue
		}
		seen[id] = true
		row, err := s.queries.GetTask(ctx, id)
		if err == sql.ErrNoRows {
			continue // deleted since the index was read
		}
		if err != nil {
			return nil, fmt.Errorf("loading search result %d: %w", id, err)
		}
		tasks = append(tasks, taskFromRow(row))
	}
	s.attachRelations(ctx, tasks)
	return tasks, nil
}

func (s *TaskService) matchIDs(ctx context.Context, match string, limit int64) ([]int64, error) {
	return s.queryIDs(ctx,
		`SELECT tasks.id FROM tasks
		 JOIN tasks_fts ON tasks.id = tasks_fts.rowid
		 WHERE tasks_fts MATCH ? AND tasks.is_archived = 0
		 ORDER BY rank LIMIT ?`, match, limit)
}

func (s *TaskService) queryIDs(ctx context.Context, query string, args ...any) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// quoteFTS turns free text into an FTS5 query that matches all its words.
// Words without a letter or digit are dropped: FTS5 does not index them.
func quoteFTS(query string) string {
	var words []string
	for _, w := range strings.Fields(query) {
		if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
			words = append(words, `"`+strings.ReplaceAll(w, `"`, `""`)+`"`)
		}
	}
	return strings.Join(words, " ")
}

// Archive marks a completed task as archived.
func (s *TaskService) Archive(ctx context.Context, id int64) (Task, error) {
	row, err := s.queries.ArchiveTask(ctx, id)
	if err != nil {
		if err == sql.ErrNoRows {
			return Task{}, fmt.Errorf("task %d: %w (must be done to archive)", id, ErrNotFound)
		}
		return Task{}, fmt.Errorf("archiving task %d: %w", id, err)
	}
	task := taskFromRow(row)
	s.fireHook(EventTaskArchive, task)
	return task, nil
}

// Unarchive restores an archived task back to done status.
func (s *TaskService) Unarchive(ctx context.Context, id int64) (Task, error) {
	row, err := s.queries.UnarchiveTask(ctx, id)
	if err != nil {
		if err == sql.ErrNoRows {
			return Task{}, fmt.Errorf("task %d: %w (not archived)", id, ErrNotFound)
		}
		return Task{}, fmt.Errorf("unarchiving task %d: %w", id, err)
	}
	return taskFromRow(row), nil
}

// ListArchived returns archived tasks with pagination.
func (s *TaskService) ListArchived(ctx context.Context, filter ListTasksFilter) (ListResult, error) {
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}

	params := generated.ListArchivedFilteredParams{
		Lim: filter.Limit,
		Off: filter.Offset,
	}
	countParams := generated.CountArchivedFilteredParams{}

	if filter.Type != "" {
		params.Type = filter.Type
		countParams.Type = filter.Type
	}
	if filter.Category != "" {
		params.Category = filter.Category
		countParams.Category = filter.Category
	}
	if filter.CreatedAfter != nil {
		params.CreatedAfter = *filter.CreatedAfter
		countParams.CreatedAfter = *filter.CreatedAfter
	}
	if filter.CreatedBefore != nil {
		params.CreatedBefore = *filter.CreatedBefore
		countParams.CreatedBefore = *filter.CreatedBefore
	}

	total, err := s.queries.CountArchivedFiltered(ctx, countParams)
	if err != nil {
		return ListResult{}, fmt.Errorf("counting archived tasks: %w", err)
	}

	rows, err := s.queries.ListArchivedFiltered(ctx, params)
	if err != nil {
		return ListResult{}, fmt.Errorf("listing archived tasks: %w", err)
	}

	tasks := make([]Task, len(rows))
	for i, row := range rows {
		tasks[i] = taskFromRow(row)
	}

	totalPages := (total + filter.Limit - 1) / filter.Limit
	page := filter.Offset/filter.Limit + 1

	return ListResult{
		Tasks:      tasks,
		Total:      total,
		Limit:      filter.Limit,
		Offset:     filter.Offset,
		TotalPages: totalPages,
		Page:       page,
	}, nil
}

// ArchiveCompletedBefore archives all done tasks completed before the given time.
func (s *TaskService) ArchiveCompletedBefore(ctx context.Context, before time.Time) (int64, error) {
	result, err := s.queries.ArchiveCompletedBefore(ctx, sql.NullTime{Time: before, Valid: true})
	if err != nil {
		return 0, fmt.Errorf("auto-archiving tasks: %w", err)
	}
	count, _ := result.RowsAffected()
	return count, nil
}

// CountArchived returns the total number of archived tasks.
func (s *TaskService) CountArchived(ctx context.Context) (int64, error) {
	return s.queries.CountArchived(ctx)
}

// taskFromRow converts a generated.Task to a domain Task.
func taskFromRow(row generated.Task) Task {
	t := Task{
		ID:         row.ID,
		Type:       TaskType(row.Type),
		Title:      row.Title,
		Status:     TaskStatus(row.Status),
		Priority:   row.Priority,
		IsArchived: row.IsArchived != 0,
		Source:     Source(row.Source),
		CreatedAt:  row.CreatedAt,
		UpdatedAt:  row.UpdatedAt,
		CreatedBy:  row.CreatedBy,
	}

	if row.Description.Valid {
		t.Description = row.Description.String
	}
	if row.Category.Valid {
		t.Category = row.Category.String
	}
	if row.CompletedAt.Valid {
		t.CompletedAt = &row.CompletedAt.Time
	}
	if row.AssignedTo.Valid {
		t.AssignedTo = &row.AssignedTo.Int64
	}
	if row.Phase.Valid {
		t.Phase = row.Phase.String
	}
	if row.ParentID.Valid {
		t.ParentID = &row.ParentID.Int64
	}
	t.ChildOrder = row.ChildOrder
	if row.Metadata.Valid {
		var meta TaskMetadata
		if json.Unmarshal([]byte(row.Metadata.String), &meta) == nil {
			if meta.ConversationID != "" || meta.SessionID != "" {
				t.Metadata = &meta
			}
		}
	}

	return t
}

func serializeMetadata(conversationID, sessionID string) sql.NullString {
	if conversationID == "" && sessionID == "" {
		return sql.NullString{}
	}
	meta := TaskMetadata{
		ConversationID: conversationID,
		SessionID:      sessionID,
	}
	b, err := json.Marshal(meta)
	if err != nil {
		return sql.NullString{}
	}
	return sql.NullString{String: string(b), Valid: true}
}

func toNullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}
