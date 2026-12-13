package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tomas-chudjak/kleidi-task/internal/config"
	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/render"
)

// Tool input types

type TaskCreateInput struct {
	Project        string `json:"project" jsonschema:"project slug or 'current'"`
	Title          string `json:"title" jsonschema:"task title"`
	Type           string `json:"type,omitempty" jsonschema:"work item type (built-in: task, bug, feature, hotfix; or any custom type)"`
	Description    string `json:"description,omitempty" jsonschema:"task description"`
	Priority       int64  `json:"priority,omitempty" jsonschema:"higher number means higher priority"`
	Category       string `json:"category,omitempty" jsonschema:"category/area of work (e.g. backend, frontend, design)"`
	ConversationID string `json:"conversation_id,omitempty" jsonschema:"ID of the AI conversation that created this task"`
	SessionID      string `json:"session_id,omitempty" jsonschema:"ID of the MCP session"`
}

type TaskListInput struct {
	Project       string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	Status        string `json:"status,omitempty" jsonschema:"filter by status: todo, doing or done (comma-separated for several)"`
	Type          string `json:"type,omitempty" jsonschema:"filter by type: task, bug, feature, hotfix or a custom type (comma-separated for several)"`
	Category      string `json:"category,omitempty" jsonschema:"filter by category (comma-separated for multi-select)"`
	MinPriority   *int64 `json:"min_priority,omitempty" jsonschema:"minimum priority filter"`
	CreatedAfter  string `json:"created_after,omitempty" jsonschema:"filter tasks created after this date (ISO 8601)"`
	CreatedBefore string `json:"created_before,omitempty" jsonschema:"filter tasks created before this date (ISO 8601)"`
	Limit         int64  `json:"limit,omitempty" jsonschema:"max results (default 50)"`
	Offset        int64  `json:"offset,omitempty" jsonschema:"offset for pagination (default 0)"`
}

type TaskGetInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID"`
}

type TaskUpdateInput struct {
	Project     string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID          int64  `json:"id" jsonschema:"task ID"`
	Title       string `json:"title,omitempty" jsonschema:"new title"`
	Description string `json:"description,omitempty" jsonschema:"new description"`
	Status      string `json:"status,omitempty" jsonschema:"new status: todo, doing or done"`
	Type        string `json:"type,omitempty" jsonschema:"new type (task, bug, feature, hotfix, or custom)"`
	Priority    *int64 `json:"priority,omitempty" jsonschema:"new priority"`
	Category    string `json:"category,omitempty" jsonschema:"new category"`

	Section         string  `json:"section,omitempty" jsonschema:"heading of the one description section to replace, e.g. 'Design'; added when missing"`
	SectionContent  *string `json:"section_content,omitempty" jsonschema:"new content of that section, without its heading; required with section"`
	ExpectedVersion *int64  `json:"expected_version,omitempty" jsonschema:"version from task_get; the update is rejected if the text changed since"`
}

type TaskNextInput struct {
	Project  string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	Claim    bool   `json:"claim,omitempty" jsonschema:"claim the task for this session"`
	Type     string `json:"type,omitempty" jsonschema:"only these types (comma-separated)"`
	Category string `json:"category,omitempty" jsonschema:"only these categories (comma-separated)"`
}

type TaskClaimInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID"`
	Force   bool   `json:"force,omitempty" jsonschema:"take the task over although it is blocked or another session holds it; only when the user agrees"`
}

type TaskNoteInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID"`
	Note    string `json:"note" jsonschema:"markdown text to append"`
}

type TaskDependInput struct {
	Project string  `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64   `json:"id" jsonschema:"the task that has to wait"`
	Add     []int64 `json:"add,omitempty" jsonschema:"IDs of tasks it depends on"`
	Remove  []int64 `json:"remove,omitempty" jsonschema:"IDs of tasks it no longer depends on"`
}

type TaskCompleteInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID"`
}

type TaskDeleteInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID"`
}

type TaskArchiveInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID"`
}

type TaskSearchInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	Query   string `json:"query" jsonschema:"words to search for; FTS5 operators also work"`
	Limit   int64  `json:"limit,omitempty" jsonschema:"max results (default 20)"`
}

type CategoryListInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
}

type CategoryCreateInput struct {
	Project string `json:"project" jsonschema:"project slug or 'current'"`
	Name    string `json:"name" jsonschema:"category name (e.g. backend, frontend, design)"`
	Color   string `json:"color,omitempty" jsonschema:"hex color (default: #8a8dab)"`
}

type CategoryListOutput struct {
	Categories []core.Category `json:"categories"`
}

type CategoryOutput struct {
	Category core.Category `json:"category"`
}

type TaskBulkUpdateInput struct {
	Project  string  `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	IDs      []int64 `json:"ids" jsonschema:"list of task IDs to update"`
	Status   string  `json:"status,omitempty" jsonschema:"new status for all: todo, doing or done"`
	Type     string  `json:"type,omitempty" jsonschema:"new type for all (task, bug, feature, hotfix, or custom)"`
	Priority *int64  `json:"priority,omitempty" jsonschema:"new priority for all"`
	Category string  `json:"category,omitempty" jsonschema:"new category for all"`
}

type TaskBulkCompleteInput struct {
	Project string  `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	IDs     []int64 `json:"ids" jsonschema:"list of task IDs to mark as done"`
}

type BulkOutput struct {
	Updated int      `json:"updated"`
	Errors  []string `json:"errors,omitempty"`
}

type ExtendedStatsOutput struct {
	Stats core.ExtendedStats `json:"stats"`
}

type ProjectBackupInput struct {
	Slug   string `json:"slug,omitempty" jsonschema:"project slug (default: current)"`
	Output string `json:"output,omitempty" jsonschema:"output path (default: .tasks/backups/tasks_<timestamp>.db)"`
}

type ProjectBackupOutput struct {
	Path string `json:"path"`
}

type ProjectStatsInput struct {
	Slug string `json:"slug,omitempty" jsonschema:"project slug (default: current)"`
}

// Tool output types — used for structured content

type TaskOutput struct {
	Task core.Task `json:"task"`
}

type TaskListOutput struct {
	Tasks []core.Task `json:"tasks"`
	Count int         `json:"count"`
}

type DeleteOutput struct {
	Success bool `json:"success"`
}

type ProjectListOutput struct {
	Projects []core.Project `json:"projects"`
}

type ProjectStatsOutput struct {
	Stats core.ProjectStats `json:"stats"`
}

type ProjectCurrentOutput struct {
	Project *core.Project `json:"project,omitempty"`
	Path    string        `json:"path,omitempty"`
}

type TaskAdvanceInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID to advance to next phase"`
}

type TaskAdvanceOutput struct {
	Result core.AdvanceResult `json:"result"`
}

type TaskHistoryInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID to get workflow history for"`
}

type TaskHistoryOutput struct {
	History []core.HistoryEntry `json:"history"`
	Count   int                 `json:"count"`
}

type TaskSuggestInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
}

type TaskSuggestOutput struct {
	Suggestions []core.Suggestion `json:"suggestions"`
	Count       int               `json:"count"`
	New         int               `json:"new"`
	Duplicates  int               `json:"duplicates"`
}

type TemplateGetInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	Type    string `json:"type" jsonschema:"task type to get template for (task, bug, feature, hotfix, or custom)"`
}

type TemplateGetOutput struct {
	Template *core.TaskTemplate `json:"template,omitempty"`
}

type TaskReviewInput struct {
	Project string `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID      int64  `json:"id" jsonschema:"task ID to review"`
}

type TaskReviewOutput struct {
	Review *core.TaskReview `json:"review,omitempty"`
}

type TaskSplitInput struct {
	Project  string           `json:"project,omitempty" jsonschema:"project slug or 'current'"`
	ID       int64            `json:"id" jsonschema:"ID of the task to split"`
	Children []core.ChildSpec `json:"children" jsonschema:"ordered child tasks to create; each needs a title and may carry its own description"`
}

type TaskSplitOutput struct {
	Parent   core.Task   `json:"parent"`
	Children []core.Task `json:"children"`
}

func (s *Server) registerTools() {
	addTool(s, &mcp.Tool{
		Name:        "task_create",
		Description: "Create a new task or bug in a project. REQUIRED: call template_get first to fetch the template for the task type, fill in every template section using the task context, and pass the completed template as the description. This is validated server-side — when the project runs strict template enforcement, a description missing template sections is rejected with the list of missing headings.",
	}, s.taskCreate)

	addTool(s, &mcp.Tool{
		Name:        "template_get",
		Description: "Get the description template for a task type. Use this BEFORE task_create to fetch the template, fill in each section with relevant content, then pass the filled template as the description to task_create.",
		Annotations: readOnly,
	}, s.templateGet)

	addTool(s, &mcp.Tool{
		Name:        "task_review",
		Description: "Review a task description for gaps, conflicts and unmade decisions before implementation starts. Returns the description, the sections its type requires, and the review instruction — it performs no writes. Apply what you find with task_update: anything with a single obvious answer goes into its section, everything else becomes a question under '## Open questions'.",
		Annotations: readOnly,
	}, s.taskReview)

	addTool(s, &mcp.Tool{
		Name:        "task_split",
		Description: "Split a task into ordered child tasks — the PR-sized chunks the work will land in. Children inherit the parent's type, priority and category; one without its own description gets the type's template skeleton, since the parent carries the spec. Nesting is one level: a child cannot be split further, and a parent cannot be completed while any child is open.",
	}, s.taskSplit)

	addTool(s, &mcp.Tool{
		Name:        "task_list",
		Description: "List tasks with optional filters by project, status, and type. Returns a pre-rendered canonical markdown table in the text content — print it verbatim, do not reformat, re-sort or summarize it.",
		Annotations: readOnly,
	}, s.taskList)

	addTool(s, &mcp.Tool{
		Name:        "task_search",
		Description: "Search tasks by title or description (full-text search). Returns the same pre-rendered canonical markdown table as task_list — print it verbatim.",
		Annotations: readOnly,
	}, s.taskSearch)

	addTool(s, &mcp.Tool{
		Name:        "task_get",
		Description: "Get a task with its description, notes, dependencies, children and the instruction for its current workflow phase. Call this before starting work on a task.",
		Annotations: readOnly,
	}, s.taskGet)

	addTool(s, &mcp.Tool{
		Name:        "task_update",
		Description: "Update an existing task. To change part of the description, pass section and section_content instead of rewriting the whole text. To log progress use task_note, not the description. Pass expected_version (from task_get) when replacing a description, so a newer text is not overwritten.",
	}, s.taskUpdate)

	addTool(s, &mcp.Tool{
		Name:        "task_complete",
		Description: "Mark a task as done. Reports which tasks this unblocked.",
	}, s.taskComplete)

	addTool(s, &mcp.Tool{
		Name:        "task_delete",
		Description: "Delete a task and its children. Restorable with 'klt restore <id>' in the terminal.",
	}, s.taskDelete)

	addTool(s, &mcp.Tool{
		Name:        "task_archive",
		Description: "Archive a completed task (removes it from active views)",
	}, s.taskArchive)

	addTool(s, &mcp.Tool{
		Name:        "task_unarchive",
		Description: "Unarchive a task (restore it back to done status)",
	}, s.taskUnarchive)

	addTool(s, &mcp.Tool{
		Name:        "category_list",
		Description: "List all categories for a project",
		Annotations: readOnly,
	}, s.categoryList)

	addTool(s, &mcp.Tool{
		Name:        "category_create",
		Description: "Create a new category (area of work like backend, frontend, design)",
	}, s.categoryCreate)

	addTool(s, &mcp.Tool{
		Name:        "task_bulk_update",
		Description: "Update multiple tasks at once (change status, type, priority, or category for a list of task IDs)",
	}, s.taskBulkUpdate)

	addTool(s, &mcp.Tool{
		Name:        "task_bulk_complete",
		Description: "Mark multiple tasks as done at once",
	}, s.taskBulkComplete)

	addTool(s, &mcp.Tool{
		Name:        "project_stats_extended",
		Description: "Get extended project statistics: velocity (completed this week), type breakdown, recent completions",
		Annotations: readOnly,
	}, s.projectStatsExtended)

	addTool(s, &mcp.Tool{
		Name:        "project_backup",
		Description: "Create a consistent backup of the project's task database",
	}, s.projectBackup)

	addTool(s, &mcp.Tool{
		Name:        "project_list",
		Description: "List all registered projects",
		Annotations: readOnly,
	}, s.projectList)

	addTool(s, &mcp.Tool{
		Name:        "project_current",
		Description: "Get the current project based on working directory",
		Annotations: readOnly,
	}, s.projectCurrent)

	addTool(s, &mcp.Tool{
		Name:        "project_stats",
		Description: "Get task statistics for a project (todo/doing/done counts, open bugs)",
		Annotations: readOnly,
	}, s.projectStats)

	addTool(s, &mcp.Tool{
		Name:        "task_advance",
		Description: "Advance a task to the next workflow phase. Returns suggested skills to execute for the new phase.",
	}, s.taskAdvance)

	addTool(s, &mcp.Tool{
		Name:        "task_history",
		Description: "Get workflow phase transition history for a task. Shows all phase changes, trigger executions, and their results.",
		Annotations: readOnly,
	}, s.taskHistory)

	addTool(s, &mcp.Tool{
		Name:        "task_next",
		Description: "Find the next task to work on: highest priority, not blocked, not taken. With claim=true it is claimed in the same step, so parallel sessions never get the same task.",
	}, s.taskNext)

	addTool(s, &mcp.Tool{
		Name:        "task_claim",
		Description: "Claim a task for this session and move it to doing. Refused while another active session works on it or while it is blocked. Set the status back to todo to release it.",
	}, s.taskClaim)

	addTool(s, &mcp.Tool{
		Name:        "task_note",
		Description: "Append a note to a task's work log: progress, decisions, commits, what is left. Notes are never overwritten, so use this instead of editing the description, and leave one before ending a session with unfinished work.",
	}, s.taskNote)

	addTool(s, &mcp.Tool{
		Name:        "task_depend",
		Description: "Add or remove dependencies: the task stays blocked until every task it depends on is done. Cycles are rejected.",
	}, s.taskDepend)

	addTool(s, &mcp.Tool{
		Name:        "project_overview",
		Description: "Show unfinished work across all registered projects: open, in progress, blocked and stale counts, and the next task of each.",
		Annotations: readOnly,
	}, s.projectOverview)

	addTool(s, &mcp.Tool{
		Name:        "task_suggest",
		Description: "Scan source code for TODO/FIXME/HACK/XXX comments and suggest new tasks. Checks for duplicates against existing tasks.",
		Annotations: readOnly,
	}, s.taskSuggest)
}

func (s *Server) taskCreate(ctx context.Context, req *mcp.CallToolRequest, input TaskCreateInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	title := input.Title
	taskType := core.TypeTask
	if input.Type != "" {
		taskType = core.TaskType(input.Type)
	} else {
		// No explicit type — try prefix detection
		taskType, title = core.DetectTypeFromTitle(title, core.TypeTask)
	}

	task, err := taskService.Create(ctx, core.CreateTaskInput{
		Title:          title,
		Description:    input.Description,
		Type:           taskType,
		Priority:       input.Priority,
		Category:       input.Category,
		ConversationID: input.ConversationID,
		SessionID:      input.SessionID,
		Source:         core.SourceMCP,
	})
	if err != nil {
		return nil, TaskOutput{}, err
	}

	text := fmt.Sprintf("Created %s #%d: %s", task.Type, task.ID, task.Title)
	return textResult(text), TaskOutput{Task: task}, nil
}

func (s *Server) templateGet(ctx context.Context, req *mcp.CallToolRequest, input TemplateGetInput) (*mcp.CallToolResult, TemplateGetOutput, error) {
	projectPath, err := s.resolveProjectPath(input.Project)
	if err != nil {
		return nil, TemplateGetOutput{}, err
	}

	templateService, err := s.projectService.TemplateServiceFor(projectPath)
	if err != nil {
		return nil, TemplateGetOutput{}, err
	}

	tmpl, err := templateService.GetByType(ctx, input.Type)
	if err != nil || tmpl.Description == "" {
		return textResult(fmt.Sprintf("No template found for type '%s'. Create the task without a template.", input.Type)), TemplateGetOutput{}, nil
	}

	// Agent rules are returned alongside the skeleton, never concatenated into
	// it: they instruct the agent filling the template and must not end up in
	// the stored task description.
	var b strings.Builder
	fmt.Fprintf(&b, "Template for type '%s':\n\n%s\n", input.Type, tmpl.Description)
	if tmpl.AgentRules != "" {
		fmt.Fprintf(&b, "\nRules for filling this template (instructions for you — do NOT copy them into the description):\n\n%s\n", tmpl.AgentRules)
	}
	b.WriteString("\nFill in every section, then pass the completed text as the description to task_create. Anything you cannot answer from the available context belongs under '## Open questions' as a question — never as a placeholder inside another section.")

	return textResult(b.String()), TemplateGetOutput{Template: &tmpl}, nil
}

func (s *Server) taskReview(ctx context.Context, req *mcp.CallToolRequest, input TaskReviewInput) (*mcp.CallToolResult, TaskReviewOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskReviewOutput{}, err
	}

	review, err := taskService.Review(ctx, input.ID)
	if err != nil {
		return nil, TaskReviewOutput{}, err
	}

	return textResult(formatReview(review)), TaskReviewOutput{Review: &review}, nil
}

func (s *Server) taskSplit(ctx context.Context, req *mcp.CallToolRequest, input TaskSplitInput) (*mcp.CallToolResult, TaskSplitOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskSplitOutput{}, err
	}

	children, err := taskService.Split(ctx, input.ID, input.Children)
	if err != nil {
		return nil, TaskSplitOutput{}, err
	}

	parent, err := taskService.Get(ctx, input.ID)
	if err != nil {
		return nil, TaskSplitOutput{}, err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Split %s #%d into %d child task(s):\n", parent.Type, parent.ID, len(children))
	for _, c := range children {
		fmt.Fprintf(&b, "%d. #%d %s\n", c.ChildOrder, c.ID, c.Title)
	}
	b.WriteString("\n#" + fmt.Sprintf("%d", parent.ID) + " cannot be completed until every child is done.")

	return textResult(b.String()), TaskSplitOutput{Parent: parent, Children: children}, nil
}

// formatReview renders a review request for the agent. Structure first, then
// the spec, then the instruction — the agent reads the constraints before the
// content it is judging.
func formatReview(r core.TaskReview) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Review of %s #%d: %s\n", r.Type, r.TaskID, r.Title)
	if r.Phase != "" {
		fmt.Fprintf(&b, "Phase: %s\n", r.Phase)
	}

	if len(r.MissingSections) > 0 {
		fmt.Fprintf(&b, "\nMissing sections: %s\n", strings.Join(r.MissingSections, ", "))
	}
	if len(r.EmptySections) > 0 {
		fmt.Fprintf(&b, "Empty sections: %s\n", strings.Join(r.EmptySections, ", "))
	}
	if len(r.MissingSections) == 0 && len(r.EmptySections) == 0 {
		b.WriteString("\nAll required sections are present and non-empty.\n")
	}
	if r.OpenQuestions != "" {
		fmt.Fprintf(&b, "\nAlready open:\n%s\n", r.OpenQuestions)
	}

	fmt.Fprintf(&b, "\n--- Current description ---\n\n%s\n", r.Description)

	if r.Instruction != "" {
		fmt.Fprintf(&b, "\n--- Review instruction ---\n\n%s\n", r.Instruction)
	}

	return b.String()
}

func (s *Server) taskList(ctx context.Context, req *mcp.CallToolRequest, input TaskListInput) (*mcp.CallToolResult, TaskListOutput, error) {
	projectPath, err := s.resolveProjectPath(input.Project)
	if err != nil {
		return nil, TaskListOutput{}, err
	}

	taskService, err := s.projectService.TaskServiceFor(projectPath)
	if err != nil {
		return nil, TaskListOutput{}, err
	}

	filter := core.ListTasksFilter{Limit: input.Limit, Offset: input.Offset}
	if input.Status != "" {
		filter.Status = input.Status
	}
	if input.Type != "" {
		filter.Type = input.Type
	}
	if input.Category != "" {
		filter.Category = input.Category
	}
	if input.MinPriority != nil {
		filter.MinPriority = input.MinPriority
	}
	if input.CreatedAfter != "" {
		filter.CreatedAfter = &input.CreatedAfter
	}
	if input.CreatedBefore != "" {
		filter.CreatedBefore = &input.CreatedBefore
	}

	result, err := taskService.ListWithCount(ctx, filter)
	if err != nil {
		return nil, TaskListOutput{}, err
	}

	text := render.Markdown(result.Tasks, s.listMeta(ctx, projectPath, taskService, result))
	return textResult(text), TaskListOutput{Tasks: result.Tasks, Count: len(result.Tasks)}, nil
}

// listMeta builds the canonical header context for a rendered task list. It
// degrades gracefully: a missing registry entry or a failing stats query costs
// the header line, never the list itself.
func (s *Server) listMeta(ctx context.Context, projectPath string, taskService *core.TaskService, result core.ListResult) render.ListMeta {
	name := filepath.Base(projectPath)
	if p, err := s.projectService.GetByPath(projectPath); err == nil {
		name = p.Name
	}

	stats, err := taskService.Stats(ctx)
	if err != nil {
		return render.ListMeta{
			Project:    name,
			Page:       result.Page,
			TotalPages: result.TotalPages,
			Total:      result.Total,
		}
	}

	return render.MetaFor(name, stats, result)
}

func (s *Server) taskSearch(ctx context.Context, req *mcp.CallToolRequest, input TaskSearchInput) (*mcp.CallToolResult, TaskListOutput, error) {
	projectPath, err := s.resolveProjectPath(input.Project)
	if err != nil {
		return nil, TaskListOutput{}, err
	}

	taskService, err := s.projectService.TaskServiceFor(projectPath)
	if err != nil {
		return nil, TaskListOutput{}, err
	}

	tasks, err := taskService.Search(ctx, input.Query, input.Limit)
	if err != nil {
		return nil, TaskListOutput{}, err
	}

	meta := s.listMeta(ctx, projectPath, taskService, core.ListResult{})
	text := render.Markdown(tasks, meta)
	return textResult(text), TaskListOutput{Tasks: tasks, Count: len(tasks)}, nil
}

func (s *Server) taskGet(ctx context.Context, req *mcp.CallToolRequest, input TaskGetInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	detail, err := taskService.Detail(ctx, input.ID)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	return textResult(s.detailText(ctx, input.Project, detail)), TaskOutput{Task: detail.Task}, nil
}

// detailText renders a task together with its workflow context. A workflow that
// cannot be read costs only its own lines.
func (s *Server) detailText(ctx context.Context, project string, detail core.TaskDetail) string {
	if path, err := s.resolveProjectPath(project); err == nil {
		if wf, err := s.projectService.WorkflowServiceFor(path); err == nil {
			if wc, err := wf.GetContext(ctx, detail.Task); err == nil && len(wc.Phases) > 1 {
				detail.Workflow = &wc
			}
		}
	}
	return render.Detail(detail)
}

func (s *Server) taskUpdate(ctx context.Context, req *mcp.CallToolRequest, input TaskUpdateInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	updateInput := core.UpdateTaskInput{}
	if input.Title != "" {
		updateInput.Title = &input.Title
	}
	if input.Description != "" {
		updateInput.Description = &input.Description
	}
	if input.Status != "" {
		s := core.TaskStatus(input.Status)
		updateInput.Status = &s
	}
	if input.Type != "" {
		t := core.TaskType(input.Type)
		updateInput.Type = &t
	}
	if input.Priority != nil {
		updateInput.Priority = input.Priority
	}
	if input.Category != "" {
		updateInput.Category = &input.Category
	}
	if input.Section != "" {
		updateInput.Section = &core.SectionEdit{Heading: input.Section, Content: input.SectionContent}
	} else if input.SectionContent != nil {
		return nil, TaskOutput{}, fmt.Errorf("%w: section_content needs a section", core.ErrInvalidInput)
	}
	updateInput.ExpectedVersion = input.ExpectedVersion
	updateInput.ClaimFor = s.sessionName(req)

	task, err := taskService.Update(ctx, input.ID, updateInput)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	text := fmt.Sprintf("Updated task #%d: %s [%s] (version %d)", task.ID, task.Title, task.Status, task.Version)

	switch task.Status {
	case core.StatusDone:
		if input.Status != "" {
			text += unblockedText(ctx, taskService, task.ID)
		}
	case core.StatusDoing:
		if input.Status != "" {
			text += s.claimWarning(req, task)
		}
	}
	return textResult(text), TaskOutput{Task: task}, nil
}

func (s *Server) taskComplete(ctx context.Context, req *mcp.CallToolRequest, input TaskCompleteInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	task, err := taskService.Complete(ctx, input.ID)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	text := fmt.Sprintf("Completed task #%d: %s", task.ID, task.Title) + unblockedText(ctx, taskService, task.ID)
	return textResult(text), TaskOutput{Task: task}, nil
}

func (s *Server) taskDelete(ctx context.Context, req *mcp.CallToolRequest, input TaskDeleteInput) (*mcp.CallToolResult, DeleteOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, DeleteOutput{}, err
	}

	if err := taskService.Delete(ctx, input.ID); err != nil {
		return nil, DeleteOutput{}, err
	}

	return textResult(fmt.Sprintf("Deleted task #%d", input.ID)), DeleteOutput{Success: true}, nil
}

func (s *Server) taskArchive(ctx context.Context, req *mcp.CallToolRequest, input TaskArchiveInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	task, err := taskService.Archive(ctx, input.ID)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	return textResult(fmt.Sprintf("Archived task #%d: %s", task.ID, task.Title)), TaskOutput{Task: task}, nil
}

func (s *Server) taskUnarchive(ctx context.Context, req *mcp.CallToolRequest, input TaskArchiveInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	task, err := taskService.Unarchive(ctx, input.ID)
	if err != nil {
		return nil, TaskOutput{}, err
	}

	return textResult(fmt.Sprintf("Unarchived task #%d: %s (back to done)", task.ID, task.Title)), TaskOutput{Task: task}, nil
}

func (s *Server) projectBackup(ctx context.Context, req *mcp.CallToolRequest, input ProjectBackupInput) (*mcp.CallToolResult, ProjectBackupOutput, error) {
	var projectPath string
	if input.Slug != "" && input.Slug != "current" {
		project, err := s.projectService.GetBySlug(input.Slug)
		if err != nil {
			return nil, ProjectBackupOutput{}, err
		}
		projectPath = project.Path
	} else {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, ProjectBackupOutput{}, fmt.Errorf("getting working directory: %w", err)
		}
		projectPath, err = s.projectService.DetectProject(cwd)
		if err != nil {
			return nil, ProjectBackupOutput{}, err
		}
	}

	backupPath, err := s.projectService.Backup(projectPath, input.Output)
	if err != nil {
		return nil, ProjectBackupOutput{}, err
	}

	return textResult(fmt.Sprintf("Backup created: %s", backupPath)), ProjectBackupOutput{Path: backupPath}, nil
}

func (s *Server) projectList(ctx context.Context, req *mcp.CallToolRequest, input struct{}) (*mcp.CallToolResult, ProjectListOutput, error) {
	projects, err := s.projectService.List()
	if err != nil {
		return nil, ProjectListOutput{}, err
	}

	text := fmt.Sprintf("Found %d project(s):\n", len(projects))
	for _, p := range projects {
		text += fmt.Sprintf("  %s — %s (%s)\n", p.Slug, p.Name, p.Path)
	}

	return textResult(text), ProjectListOutput{Projects: projects}, nil
}

func (s *Server) projectCurrent(ctx context.Context, req *mcp.CallToolRequest, input struct{}) (*mcp.CallToolResult, ProjectCurrentOutput, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, ProjectCurrentOutput{}, fmt.Errorf("getting working directory: %w", err)
	}

	projectPath, err := s.projectService.DetectProject(cwd)
	if err != nil {
		return textResult("No project found in current directory. Run 'klt init' first."), ProjectCurrentOutput{}, nil
	}

	// Try to find project in registry
	projects, _ := s.projectService.List()
	for _, p := range projects {
		if p.Path == projectPath {
			return textResult(fmt.Sprintf("Current project: %s (%s) at %s", p.Name, p.Slug, p.Path)),
				ProjectCurrentOutput{Project: &p, Path: projectPath}, nil
		}
	}

	return textResult(fmt.Sprintf("Project found at %s (not in registry)", projectPath)),
		ProjectCurrentOutput{Path: projectPath}, nil
}

func (s *Server) projectStats(ctx context.Context, req *mcp.CallToolRequest, input ProjectStatsInput) (*mcp.CallToolResult, ProjectStatsOutput, error) {
	var projectPath string
	if input.Slug != "" {
		project, err := s.projectService.GetBySlug(input.Slug)
		if err != nil {
			return nil, ProjectStatsOutput{}, err
		}
		projectPath = project.Path
	} else {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, ProjectStatsOutput{}, fmt.Errorf("getting working directory: %w", err)
		}
		projectPath, err = s.projectService.DetectProject(cwd)
		if err != nil {
			return nil, ProjectStatsOutput{}, err
		}
	}

	taskService, err := s.projectService.TaskServiceFor(projectPath)
	if err != nil {
		return nil, ProjectStatsOutput{}, err
	}

	stats, err := taskService.Stats(ctx)
	if err != nil {
		return nil, ProjectStatsOutput{}, err
	}

	text := fmt.Sprintf("Todo: %d | Doing: %d | Done: %d | Bugs open: %d",
		stats.Todo, stats.Doing, stats.Done, stats.BugsOpen)

	return textResult(text), ProjectStatsOutput{Stats: stats}, nil
}

// Helper methods

func (s *Server) resolveProjectPath(project string) (string, error) {
	if project != "" && project != "current" {
		p, err := s.projectService.GetBySlug(project)
		if err != nil {
			return "", err
		}
		return p.Path, nil
	}
	// Try cwd first
	cwd, err := os.Getwd()
	if err == nil {
		projectPath, err := s.projectService.DetectProject(cwd)
		if err == nil && projectPath != "" {
			return projectPath, nil
		}
	}
	// Fall back to default project from config
	cfg := config.LoadGlobal()
	if cfg.DefaultProject != "" {
		p, slugErr := s.projectService.GetBySlug(cfg.DefaultProject)
		if slugErr == nil {
			return p.Path, nil
		}
	}
	return "", core.ErrNoProject
}

func (s *Server) resolveTaskService(project string) (*core.TaskService, error) {
	projectPath, err := s.resolveProjectPath(project)
	if err != nil {
		return nil, err
	}

	return s.projectService.TaskServiceFor(projectPath)
}

func (s *Server) taskBulkUpdate(ctx context.Context, req *mcp.CallToolRequest, input TaskBulkUpdateInput) (*mcp.CallToolResult, BulkOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, BulkOutput{}, err
	}

	var updated int
	var errors []string
	for _, id := range input.IDs {
		upd := core.UpdateTaskInput{}
		if input.Status != "" {
			s := core.TaskStatus(input.Status)
			upd.Status = &s
		}
		if input.Type != "" {
			t := core.TaskType(input.Type)
			upd.Type = &t
		}
		if input.Priority != nil {
			upd.Priority = input.Priority
		}
		if input.Category != "" {
			upd.Category = &input.Category
		}
		_, err := taskService.Update(ctx, id, upd)
		if err != nil {
			errors = append(errors, fmt.Sprintf("#%d: %v", id, err))
		} else {
			updated++
		}
	}

	text := fmt.Sprintf("Updated %d/%d tasks.", updated, len(input.IDs)) + errorLines(errors)
	return textResult(text), BulkOutput{Updated: updated, Errors: errors}, nil
}

func (s *Server) taskBulkComplete(ctx context.Context, req *mcp.CallToolRequest, input TaskBulkCompleteInput) (*mcp.CallToolResult, BulkOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, BulkOutput{}, err
	}

	var updated int
	var errors []string
	for _, id := range input.IDs {
		_, err := taskService.Complete(ctx, id)
		if err != nil {
			errors = append(errors, fmt.Sprintf("#%d: %v", id, err))
		} else {
			updated++
		}
	}

	text := fmt.Sprintf("Completed %d/%d tasks.", updated, len(input.IDs)) + errorLines(errors)
	return textResult(text), BulkOutput{Updated: updated, Errors: errors}, nil
}

func (s *Server) projectStatsExtended(ctx context.Context, req *mcp.CallToolRequest, input ProjectStatsInput) (*mcp.CallToolResult, ExtendedStatsOutput, error) {
	var projectPath string
	if input.Slug != "" && input.Slug != "current" {
		project, err := s.projectService.GetBySlug(input.Slug)
		if err != nil {
			return nil, ExtendedStatsOutput{}, err
		}
		projectPath = project.Path
	} else {
		cwd, err := os.Getwd()
		if err != nil {
			return nil, ExtendedStatsOutput{}, fmt.Errorf("getting working directory: %w", err)
		}
		projectPath, err = s.projectService.DetectProject(cwd)
		if err != nil {
			return nil, ExtendedStatsOutput{}, err
		}
	}

	taskService, err := s.projectService.TaskServiceFor(projectPath)
	if err != nil {
		return nil, ExtendedStatsOutput{}, err
	}

	stats, err := taskService.ExtendedStats(ctx)
	if err != nil {
		return nil, ExtendedStatsOutput{}, err
	}

	text := fmt.Sprintf("Todo: %d | Doing: %d | Done: %d | Bugs: %d\n", stats.Todo, stats.Doing, stats.Done, stats.BugsOpen)
	text += fmt.Sprintf("Completed this week: %d | Total: %d\n", stats.CompletedThisWeek, stats.Total)
	if len(stats.TypeBreakdown) > 0 {
		text += "Type breakdown: "
		for i, tc := range stats.TypeBreakdown {
			if i > 0 {
				text += ", "
			}
			text += fmt.Sprintf("%s=%d", tc.Type, tc.Count)
		}
		text += "\n"
	}
	if len(stats.RecentCompleted) > 0 {
		text += "Recent completions:\n"
		for _, t := range stats.RecentCompleted {
			text += fmt.Sprintf("  #%d %s", t.ID, t.Title)
			if t.CompletedAt != nil {
				text += fmt.Sprintf(" (%s)", t.CompletedAt.Format("Jan 2 15:04"))
			}
			text += "\n"
		}
	}

	return textResult(text), ExtendedStatsOutput{Stats: stats}, nil
}

func (s *Server) categoryList(ctx context.Context, req *mcp.CallToolRequest, input CategoryListInput) (*mcp.CallToolResult, CategoryListOutput, error) {
	catService, err := s.resolveCategoryService(input.Project)
	if err != nil {
		return nil, CategoryListOutput{}, err
	}

	categories, err := catService.List(ctx)
	if err != nil {
		return nil, CategoryListOutput{}, err
	}

	text := fmt.Sprintf("Found %d category(ies):\n", len(categories))
	for _, c := range categories {
		text += fmt.Sprintf("  %s (%s)\n", c.Name, c.Color)
	}
	return textResult(text), CategoryListOutput{Categories: categories}, nil
}

func (s *Server) categoryCreate(ctx context.Context, req *mcp.CallToolRequest, input CategoryCreateInput) (*mcp.CallToolResult, CategoryOutput, error) {
	catService, err := s.resolveCategoryService(input.Project)
	if err != nil {
		return nil, CategoryOutput{}, err
	}

	cat, err := catService.Create(ctx, input.Name, input.Color)
	if err != nil {
		return nil, CategoryOutput{}, err
	}

	return textResult(fmt.Sprintf("Created category: %s (%s)", cat.Name, cat.Color)), CategoryOutput{Category: cat}, nil
}

func (s *Server) resolveCategoryService(project string) (*core.CategoryService, error) {
	var projectPath string

	if project != "" && project != "current" {
		p, err := s.projectService.GetBySlug(project)
		if err != nil {
			return nil, err
		}
		projectPath = p.Path
	} else {
		cwd, err := os.Getwd()
		if err == nil {
			projectPath, err = s.projectService.DetectProject(cwd)
		}
		if err != nil || projectPath == "" {
			cfg := config.LoadGlobal()
			if cfg.DefaultProject != "" {
				p, slugErr := s.projectService.GetBySlug(cfg.DefaultProject)
				if slugErr == nil {
					projectPath = p.Path
				}
			}
			if projectPath == "" {
				return nil, core.ErrNoProject
			}
		}
	}

	return s.projectService.CategoryServiceFor(projectPath)
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: text},
		},
	}
}

func errorLines(errors []string) string {
	if len(errors) == 0 {
		return ""
	}
	return "\nNot changed:\n- " + strings.Join(errors, "\n- ")
}

func (s *Server) taskSuggest(ctx context.Context, req *mcp.CallToolRequest, input TaskSuggestInput) (*mcp.CallToolResult, TaskSuggestOutput, error) {
	projectPath, err := s.resolveProjectPath(input.Project)
	if err != nil {
		return nil, TaskSuggestOutput{}, err
	}

	taskService, err := s.projectService.TaskServiceFor(projectPath)
	if err != nil {
		return nil, TaskSuggestOutput{}, err
	}

	suggestService := core.NewSuggestService(projectPath, taskService)
	suggestions, err := suggestService.Scan(ctx)
	if err != nil {
		return nil, TaskSuggestOutput{}, fmt.Errorf("scanning: %w", err)
	}

	var newCount, dupCount int
	for _, sg := range suggestions {
		if sg.ExistingTaskID != nil {
			dupCount++
		} else {
			newCount++
		}
	}

	var text string
	if len(suggestions) == 0 {
		text = "No suggestions found."
	} else {
		text = fmt.Sprintf("Found %d suggestion(s) (%d new, %d matching existing tasks)\n\n", len(suggestions), newCount, dupCount)
		for i, sg := range suggestions {
			text += core.FormatSuggestion(sg, i) + "\n"
		}
	}

	return textResult(text), TaskSuggestOutput{
		Suggestions: suggestions,
		Count:       len(suggestions),
		New:         newCount,
		Duplicates:  dupCount,
	}, nil
}

func (s *Server) taskAdvance(ctx context.Context, req *mcp.CallToolRequest, input TaskAdvanceInput) (*mcp.CallToolResult, TaskAdvanceOutput, error) {
	projectPath, err := s.resolveProjectPath(input.Project)
	if err != nil {
		return nil, TaskAdvanceOutput{}, err
	}

	wfService, err := s.projectService.WorkflowServiceFor(projectPath)
	if err != nil {
		return nil, TaskAdvanceOutput{}, err
	}

	result, err := wfService.AdvanceAs(ctx, input.ID, s.sessionName(req))
	if err != nil {
		return nil, TaskAdvanceOutput{}, err
	}

	text := fmt.Sprintf("Task #%d advanced: %s → %s", input.ID, result.PreviousPhase, result.CurrentPhase)
	if result.IsComplete {
		text += " (completed)"
	} else {
		text += s.claimWarning(req, result.Task)
	}
	if len(result.SuggestedSkills) > 0 {
		text += fmt.Sprintf("\n\nSuggested skills for phase %q:\n", result.CurrentPhase)
		for _, sk := range result.SuggestedSkills {
			text += fmt.Sprintf("  - %s\n", sk)
		}
	}

	for _, a := range result.ActionResults {
		status := "passed"
		if !a.Success {
			status = "FAILED"
		}
		text += fmt.Sprintf("\n`%s` %s\n%s\n", a.Action, status, a.Output)
	}

	// The new phase's instruction is the point of advancing, so it comes along.
	if wc, err := wfService.GetContext(ctx, result.Task); err == nil && !result.IsComplete {
		text += "\n" + render.Workflow(wc)
	}
	return textResult(text), TaskAdvanceOutput{Result: result}, nil
}

func (s *Server) taskHistory(ctx context.Context, req *mcp.CallToolRequest, input TaskHistoryInput) (*mcp.CallToolResult, TaskHistoryOutput, error) {
	projectPath, err := s.resolveProjectPath(input.Project)
	if err != nil {
		return nil, TaskHistoryOutput{}, err
	}

	wfService, err := s.projectService.WorkflowServiceFor(projectPath)
	if err != nil {
		return nil, TaskHistoryOutput{}, err
	}

	history, err := wfService.GetHistory(ctx, input.ID)
	if err != nil {
		return nil, TaskHistoryOutput{}, err
	}

	text := fmt.Sprintf("Workflow history for task #%d (%d entries):\n\n", input.ID, len(history))
	for _, h := range history {
		status := "OK"
		if !h.Success {
			status = "FAIL"
		}
		text += fmt.Sprintf("[%s] %s — %s (%s", h.CreatedAt.Format("2006-01-02 15:04:05"), h.Phase, h.Action, status)
		if h.DurationMs > 0 {
			text += fmt.Sprintf(", %dms", h.DurationMs)
		}
		text += ")\n"
		if h.Output != "" {
			text += fmt.Sprintf("  Output: %s\n", h.Output)
		}
	}

	return textResult(text), TaskHistoryOutput{History: history, Count: len(history)}, nil
}
