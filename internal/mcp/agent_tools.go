package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/render"
)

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
	return textResult(prefix + s.detailText(ctx, input.Project, detail)), TaskOutput{Task: detail.Task}, nil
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
	return textResult("Claimed for this session:\n\n" + s.detailText(ctx, input.Project, detail)), TaskOutput{Task: task}, nil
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
