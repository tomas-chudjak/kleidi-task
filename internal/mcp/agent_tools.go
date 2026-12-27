package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/render"
)

func (s *Server) roadmapAdd(ctx context.Context, req *mcp.CallToolRequest, input RoadmapAddInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	item, err := taskService.AddRoadmapItem(ctx, core.CreateTaskInput{
		Title:       input.Title,
		Description: input.Description,
		Priority:    input.Priority,
		Source:      core.SourceMCP,
	})
	if err != nil {
		return nil, TaskOutput{}, err
	}
	return textResult(fmt.Sprintf("Added R%d to the roadmap: %s", item.ID, item.Title)), TaskOutput{Task: item}, nil
}

func (s *Server) taskNext(ctx context.Context, req *mcp.CallToolRequest, input TaskNextInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	opts := core.ClaimOptions{Owner: s.sessionName(req), Type: input.Type, Category: input.Category}

	var id int64
	prefix := "Next ready task (not claimed yet):\n\n"
	if input.Claim {
		task, ok, err := taskService.ClaimNext(ctx, opts)
		if err != nil {
			return nil, TaskOutput{}, err
		}
		if ok {
			id = task.ID
			prefix = "Claimed for this session:\n\n"
		}
	} else {
		ready, err := taskService.Ready(ctx, 1, opts)
		if err != nil {
			return nil, TaskOutput{}, err
		}
		if len(ready) > 0 {
			id = ready[0].ID
		}
	}
	if id == 0 {
		return textResult("No task is ready. Everything open is in progress, blocked, or outside the filter."), TaskOutput{}, nil
	}

	detail, err := taskService.Detail(ctx, id)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	text := prefix + s.detailText(ctx, input.Project, detail)
	if input.Claim {
		text += s.remainingText(ctx, input.Project, detail.Task)
	}
	return textResult(text), TaskOutput{Task: detail.Task}, nil
}

func (s *Server) taskClaim(ctx context.Context, req *mcp.CallToolRequest, input TaskClaimInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	task, err := taskService.Claim(ctx, input.ID, core.ClaimOptions{Owner: s.sessionName(req), Force: input.Force})
	if err != nil {
		return nil, TaskOutput{}, err
	}
	detail, err := taskService.Detail(ctx, task.ID)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	return textResult("Claimed for this session:\n\n" + s.detailText(ctx, input.Project, detail) + s.remainingText(ctx, input.Project, task)), TaskOutput{Task: task}, nil
}

func (s *Server) taskNote(ctx context.Context, req *mcp.CallToolRequest, input TaskNoteInput) (*mcp.CallToolResult, any, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, nil, err
	}
	if _, err := taskService.AddNote(ctx, input.ID, s.sessionName(req), input.Note); err != nil {
		return nil, nil, err
	}
	return textResult(fmt.Sprintf("Added a note to task #%d", input.ID)), nil, nil
}

func (s *Server) taskDepend(ctx context.Context, req *mcp.CallToolRequest, input TaskDependInput) (*mcp.CallToolResult, TaskOutput, error) {
	taskService, err := s.resolveTaskService(input.Project)
	if err != nil {
		return nil, TaskOutput{}, err
	}
	if len(input.Add) == 0 && len(input.Remove) == 0 {
		return nil, TaskOutput{}, fmt.Errorf("%w: pass add or remove", core.ErrInvalidInput)
	}

	var task core.Task
	if len(input.Remove) > 0 {
		if task, err = taskService.RemoveDependencies(ctx, input.ID, input.Remove); err != nil {
			return nil, TaskOutput{}, err
		}
	}
	if len(input.Add) > 0 {
		if task, err = taskService.AddDependencies(ctx, input.ID, input.Add); err != nil {
			if len(input.Remove) > 0 {
				err = fmt.Errorf("removed %s, but could not add: %w", core.FormatIDs(input.Remove), err)
			}
			return nil, TaskOutput{}, err
		}
	}

	text := fmt.Sprintf("Task #%d is not blocked.", task.ID)
	if task.IsBlocked() {
		text = fmt.Sprintf("Task #%d is blocked by %s.", task.ID, core.FormatIDs(task.BlockedBy))
	}
	return textResult(text), TaskOutput{Task: task}, nil
}

func (s *Server) projectOverview(ctx context.Context, req *mcp.CallToolRequest, input struct{}) (*mcp.CallToolResult, any, error) {
	overview, err := s.projectService.Overview(ctx)
	if err != nil {
		return nil, nil, err
	}
	return textResult(render.Overview(overview)), nil, nil
}

// claimWarning says why starting a task did not claim it for this session.
// Unlike task_claim, the older tools go through anyway, because their callers do
// not expect them to fail for that reason.
func (s *Server) claimWarning(req *mcp.CallToolRequest, task core.Task) string {
	switch {
	case task.Status != core.StatusDoing || task.ClaimedBy == s.sessionName(req):
		return ""
	case task.IsBlocked():
		return fmt.Sprintf("\nWarning: this task is blocked by %s.", core.FormatIDs(task.BlockedBy))
	case task.ClaimedBy != "":
		return fmt.Sprintf("\nWarning: %s is working on this task.", task.ClaimedBy)
	}
	return ""
}

// remainingText lists the phases ahead. A claim shows them all at once, because
// most sessions finish a task without advancing through it.
func (s *Server) remainingText(ctx context.Context, project string, task core.Task) string {
	path, err := s.resolveProjectPath(project)
	if err != nil {
		return ""
	}
	wf, err := s.projectService.WorkflowServiceFor(path)
	if err != nil {
		return ""
	}
	wc, err := wf.GetContext(ctx, task)
	if err != nil {
		return ""
	}
	return render.RemainingPhases(wc)
}

// newCategoryHint names the categories of the project when the given one is not
// among them. Call it before writing the task.
func (s *Server) newCategoryHint(ctx context.Context, project, category string) string {
	if category == "" {
		return ""
	}
	catService, err := s.resolveCategoryService(project)
	if err != nil {
		return ""
	}
	usage, err := catService.Usage(ctx)
	if err != nil || len(usage) == 0 {
		return ""
	}
	names := make([]string, len(usage))
	for i, u := range usage {
		if u.Name == category {
			return ""
		}
		names[i] = fmt.Sprintf("%s (%d)", u.Name, u.Tasks)
	}
	return fmt.Sprintf("\nNote: category %q is new in this project. Existing: %s. If one of them fits, change it with task_update.", category, strings.Join(names, ", "))
}

// gapsText names what a finished task lacks. In strict mode it never got here.
func gapsText(ctx context.Context, taskService *core.TaskService, task core.Task) string {
	gaps, err := taskService.FinishGaps(ctx, task)
	if err != nil || len(gaps) == 0 {
		return ""
	}
	return fmt.Sprintf("\nStill missing: %s. Add it now with task_update or task_note.", strings.Join(gaps, " and "))
}

// finishedText says what finishing a task leaves open and what it makes possible.
func finishedText(ctx context.Context, taskService *core.TaskService, task core.Task) string {
	text := gapsText(ctx, taskService, task) + unblockedText(ctx, taskService, task.ID)
	if task.RoadmapID != 0 {
		if item, err := taskService.Get(ctx, task.RoadmapID); err == nil && item.ReadyToClose() {
			text += fmt.Sprintf("\nAll steps of roadmap item R%d %q are done. Tell the user: only they decide whether to close it or add more steps.", item.ID, item.Title)
		}
	}
	return text
}

// unblockedText names the tasks that finishing the given one made ready.
func unblockedText(ctx context.Context, taskService *core.TaskService, id int64) string {
	tasks, err := taskService.UnblockedBy(ctx, id)
	if err != nil || len(tasks) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nNow unblocked:")
	for _, t := range tasks {
		fmt.Fprintf(&b, "\n- #%d %s", t.ID, t.Title)
	}
	return b.String()
}
