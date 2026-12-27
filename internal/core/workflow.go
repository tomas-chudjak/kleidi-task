package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/tomas-chudjak/kleidi-task/internal/db/generated"
)

// PhaseAction defines an action to execute when entering a phase.
type PhaseAction struct {
	Type        string `json:"type"`        // "shell" or "prompt"
	Command     string `json:"command"`     // shell command or prompt text
	Description string `json:"description"` // human-readable description
}

// HistoryEntry represents a recorded workflow phase transition.
type HistoryEntry struct {
	ID         int64     `json:"id"`
	TaskID     int64     `json:"task_id"`
	Phase      string    `json:"phase"`
	Action     string    `json:"action"`
	ActionType string    `json:"action_type"`
	Output     string    `json:"output"`
	Success    bool      `json:"success"`
	DurationMs int64     `json:"duration_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

// WorkflowDef defines the phases and triggers for a task type.
type WorkflowDef struct {
	TaskType     string              `json:"task_type"`
	Phases       []string            `json:"phases"`
	Triggers     map[string]Triggers `json:"triggers"`
	PhasePrompts map[string]string   `json:"phase_prompts"`
	// PhaseOutputs maps a phase to the description section its work must land
	// in. A phase listed here cannot be advanced past while that section is
	// still empty.
	PhaseOutputs map[string]string `json:"phase_outputs"`
	Color        string            `json:"color"`
	Prefix       string            `json:"prefix"`
	IsBuiltin    bool              `json:"is_builtin"`
}

// Triggers defines before/after skill triggers for a workflow phase.
type Triggers struct {
	Before []string `json:"before,omitempty"`
	After  []string `json:"after,omitempty"`
}

// AdvanceResult holds the result of advancing a task to the next phase.
type AdvanceResult struct {
	Task            Task           `json:"task"`
	PreviousPhase   string         `json:"previous_phase"`
	CurrentPhase    string         `json:"current_phase"`
	SuggestedSkills []string       `json:"suggested_skills,omitempty"`
	Actions         []PhaseAction  `json:"actions,omitempty"`
	ActionResults   []HistoryEntry `json:"action_results,omitempty"`
	IsComplete      bool           `json:"is_complete"`
}

// WorkflowContext provides workflow info for a task.
type WorkflowContext struct {
	CurrentPhase  string `json:"current_phase"`
	CurrentPrompt string `json:"current_prompt,omitempty"`
	// CurrentOutput names the description section this phase must write into,
	// when it declares one.
	CurrentOutput   string   `json:"current_output,omitempty"`
	NextPhase       string   `json:"next_phase,omitempty"`
	Phases          []string `json:"phases"`
	PhaseIndex      int      `json:"phase_index"`
	SuggestedSkills []string `json:"suggested_skills,omitempty"`
	// Remaining are the phases between the current one and the last.
	Remaining []PhaseStep `json:"remaining,omitempty"`
}

// PhaseStep is a phase still ahead of a task.
type PhaseStep struct {
	Phase  string `json:"phase"`
	Prompt string `json:"prompt,omitempty"`
	Output string `json:"output,omitempty"`
}

// WorkflowService manages task workflows and phase transitions.
type WorkflowService struct {
	queries *generated.Queries
	tasks   *TaskService
	// workDir is where phase triggers run. Empty disables shell triggers.
	workDir string
}

// NewWorkflowService creates a new WorkflowService.
func NewWorkflowService(db *sql.DB) *WorkflowService {
	return &WorkflowService{queries: generated.New(db), tasks: NewTaskService(db)}
}

// GetWorkflow returns the workflow definition for a task type.
func (s *WorkflowService) GetWorkflow(ctx context.Context, taskType string) (WorkflowDef, error) {
	return workflowDef(ctx, s.queries, taskType)
}

func workflowDef(ctx context.Context, q *generated.Queries, taskType string) (WorkflowDef, error) {
	row, err := q.GetWorkflow(ctx, taskType)
	if err != nil {
		if err == sql.ErrNoRows {
			// Default fallback: simple 3-phase workflow
			return WorkflowDef{
				TaskType:     taskType,
				Phases:       []string{"todo", "doing", "done"},
				Triggers:     map[string]Triggers{},
				PhaseOutputs: map[string]string{},
			}, nil
		}
		return WorkflowDef{}, fmt.Errorf("getting workflow: %w", err)
	}
	return workflowFromRow(row), nil
}

// GetContext returns workflow context for a task.
func (s *WorkflowService) GetContext(ctx context.Context, task Task) (WorkflowContext, error) {
	wf, err := s.GetWorkflow(ctx, string(task.Type))
	if err != nil {
		return WorkflowContext{}, err
	}

	phase := phaseForStatus(wf.Phases, task.Status, task.Phase)
	idx := phaseIndex(wf.Phases, phase)

	wc := WorkflowContext{
		CurrentPhase:  phase,
		CurrentPrompt: wf.PhasePrompts[phase],
		CurrentOutput: wf.PhaseOutputs[phase],
		Phases:        wf.Phases,
		PhaseIndex:    idx,
	}

	if idx < len(wf.Phases)-1 {
		nextPhase := wf.Phases[idx+1]
		wc.NextPhase = nextPhase
		if triggers, ok := wf.Triggers[nextPhase]; ok {
			wc.SuggestedSkills = append(wc.SuggestedSkills, triggers.Before...)
		}
		for _, p := range wf.Phases[idx+1 : len(wf.Phases)-1] {
			wc.Remaining = append(wc.Remaining, PhaseStep{Phase: p, Prompt: wf.PhasePrompts[p], Output: wf.PhaseOutputs[p]})
		}
	}

	return wc, nil
}

// Advance moves a task to the next phase in its workflow.
func (s *WorkflowService) Advance(ctx context.Context, taskID int64) (AdvanceResult, error) {
	return s.AdvanceAs(ctx, taskID, "")
}

// AdvanceAs is Advance on behalf of a session. While the task is in progress it
// is claimed for owner, unless another session holds it or it is blocked.
func (s *WorkflowService) AdvanceAs(ctx context.Context, taskID int64, owner string) (AdvanceResult, error) {
	var wf WorkflowDef
	var prevPhase, nextPhase string
	var newStatus TaskStatus

	mode := EnforcementOff
	if owner != "" {
		mode = s.tasks.finishMode(ctx, SourceMCP)
	}
	err := s.tasks.inTx(ctx, func(q *generated.Queries) error {
		row, err := getTaskRow(ctx, q, taskID)
		if err != nil {
			return err
		}
		if err := rejectRoadmap(row, "advanced"); err != nil {
			return err
		}
		task := taskFromRow(row)
		if wf, err = workflowDef(ctx, q, string(task.Type)); err != nil {
			return err
		}

		prevPhase = phaseForStatus(wf.Phases, task.Status, task.Phase)
		idx := phaseIndex(wf.Phases, prevPhase)
		if idx >= len(wf.Phases)-1 {
			return fmt.Errorf("%w: task #%d is already in final phase %q", ErrInvalidInput, taskID, prevPhase)
		}

		// A phase that declares an output section must have produced it. Otherwise
		// the workflow walks past a design step that left nothing behind.
		if section := wf.PhaseOutputs[prevPhase]; section != "" && !HasSectionContent(task.Description, section) {
			return fmt.Errorf(
				"%w: phase %q must record its outcome under %q in the task description before advancing — write it there with task_update",
				ErrInvalidInput, prevPhase, "## "+section,
			)
		}

		nextPhase = wf.Phases[idx+1]
		newStatus = statusFromPhase(wf.Phases, nextPhase)
		if newStatus == StatusDone {
			if err := requireNoOpenChildren(ctx, q, taskID); err != nil {
				return err
			}
			if err := requireFinished(ctx, q, mode, taskID, row.Type, task.Description); err != nil {
				return err
			}
			if err := q.DeleteClaim(ctx, taskID); err != nil {
				return fmt.Errorf("releasing claim: %w", err)
			}
		} else if err := claimIfFree(ctx, q, row, owner); err != nil {
			return err
		}
		if err := q.SetTaskPhase(ctx, generated.SetTaskPhaseParams{
			Phase:  sql.NullString{String: nextPhase, Valid: true},
			Status: string(newStatus),
			ID:     taskID,
		}); err != nil {
			return fmt.Errorf("advancing task: %w", err)
		}
		return nil
	})
	if err != nil {
		return AdvanceResult{}, err
	}

	task, err := s.tasks.Get(ctx, taskID)
	if err != nil {
		return AdvanceResult{}, err
	}

	// Record phase transition in history
	s.recordHistory(ctx, taskID, nextPhase, "phase-advance", "none", fmt.Sprintf("%s → %s", prevPhase, nextPhase), true, 0)

	// Execute actions for the new phase
	var actions []PhaseAction
	var actionResults []HistoryEntry
	var skills []string

	if triggers, ok := wf.Triggers[nextPhase]; ok {
		skills = append(skills, triggers.Before...)
		skills = append(skills, triggers.After...)

		// Execute shell actions from before triggers
		for _, skillName := range triggers.Before {
			action := s.resolveAction(skillName)
			actions = append(actions, action)
			if action.Type == "shell" {
				result := s.executeShell(ctx, taskID, nextPhase, action)
				actionResults = append(actionResults, result)
			}
		}
	}

	return AdvanceResult{
		Task:            task,
		PreviousPhase:   prevPhase,
		CurrentPhase:    nextPhase,
		SuggestedSkills: skills,
		Actions:         actions,
		ActionResults:   actionResults,
		IsComplete:      newStatus == StatusDone,
	}, nil
}

// triggerTimeout bounds a phase trigger so a hanging command cannot hold the
// caller forever.
const triggerTimeout = 5 * time.Minute

// executeShell runs a shell command and records the result.
func (s *WorkflowService) executeShell(ctx context.Context, taskID int64, phase string, action PhaseAction) HistoryEntry {
	ctx, cancel := context.WithTimeout(ctx, triggerTimeout)
	defer cancel()

	start := time.Now()
	cmd := exec.CommandContext(ctx, "sh", "-c", action.Command)
	cmd.Dir = s.workDir
	// Something the command started may outlive it and keep the output open.
	cmd.WaitDelay = 5 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	duration := time.Since(start).Milliseconds()
	success := err == nil || (errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil)

	output := stdout.String()
	if stderr.Len() > 0 {
		if output != "" {
			output += "\n"
		}
		output += stderr.String()
	}
	// Truncate output if too long
	if len(output) > 4000 {
		output = output[:4000] + "\n... (truncated)"
	}

	// The command may have used up its own deadline; the record must still land.
	entry := s.recordHistory(context.WithoutCancel(ctx), taskID, phase, action.Command, "shell", output, success, duration)
	return entry
}

// resolveAction maps a skill name to a PhaseAction.
func (s *WorkflowService) resolveAction(skillName string) PhaseAction {
	// Built-in skill mappings. They are Go commands, so in any other project the
	// name is handed to the agent instead, which knows how that project is tested.
	builtins := map[string]PhaseAction{
		"run-tests":       {Type: "shell", Command: "go test ./...", Description: "Run test suite"},
		"lint":            {Type: "shell", Command: "go vet ./...", Description: "Run linter"},
		"type-check":      {Type: "shell", Command: "go build ./...", Description: "Type check"},
		"smoke-test":      {Type: "shell", Command: "go test -short ./...", Description: "Quick smoke test"},
		"regression-test": {Type: "shell", Command: "go test -run TestRegression ./...", Description: "Regression tests"},
	}

	if action, ok := builtins[skillName]; ok && s.isGoProject() {
		return action
	}

	// Unknown skill — return as prompt for AI
	return PhaseAction{
		Type:        "prompt",
		Command:     skillName,
		Description: skillName,
	}
}

func (s *WorkflowService) isGoProject() bool {
	if s.workDir == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(s.workDir, "go.mod"))
	return err == nil
}

// ListWorkflows returns all workflow definitions.
func (s *WorkflowService) ListWorkflows(ctx context.Context) ([]WorkflowDef, error) {
	rows, err := s.queries.ListWorkflows(ctx)
	if err != nil {
		return nil, err
	}
	wfs := make([]WorkflowDef, len(rows))
	for i, r := range rows {
		wfs[i] = workflowFromRow(r)
	}
	return wfs, nil
}

// recordHistory writes a history entry to the database.
func (s *WorkflowService) recordHistory(ctx context.Context, taskID int64, phase, action, actionType, output string, success bool, durationMs int64) HistoryEntry {
	successInt := int64(0)
	if success {
		successInt = 1
	}
	row, err := s.queries.InsertWorkflowHistory(ctx, generated.InsertWorkflowHistoryParams{
		TaskID:     taskID,
		Phase:      phase,
		Action:     action,
		ActionType: actionType,
		Output:     output,
		Success:    successInt,
		DurationMs: durationMs,
	})
	if err != nil {
		return HistoryEntry{Phase: phase, Action: action, ActionType: actionType, Output: output, Success: success}
	}
	return historyFromRow(row)
}

// GetHistory returns the workflow history for a task.
func (s *WorkflowService) GetHistory(ctx context.Context, taskID int64) ([]HistoryEntry, error) {
	rows, err := s.queries.ListWorkflowHistory(ctx, taskID)
	if err != nil {
		return nil, err
	}
	entries := make([]HistoryEntry, len(rows))
	for i, r := range rows {
		entries[i] = historyFromRow(r)
	}
	return entries, nil
}

func historyFromRow(row generated.WorkflowHistory) HistoryEntry {
	return HistoryEntry{
		ID:         row.ID,
		TaskID:     row.TaskID,
		Phase:      row.Phase,
		Action:     row.Action,
		ActionType: row.ActionType,
		Output:     row.Output,
		Success:    row.Success != 0,
		DurationMs: row.DurationMs,
		CreatedAt:  row.CreatedAt,
	}
}

// phaseForStatus returns the phase a task is in. The status decides: a stored
// phase counts only while it agrees with the status, because a task can also
// change status without walking through its phases.
func phaseForStatus(phases []string, status TaskStatus, current string) string {
	if len(phases) == 0 {
		return string(status)
	}
	if slices.Contains(phases, current) && statusFromPhase(phases, current) == status {
		return current
	}
	switch {
	case status == StatusDone:
		return phases[len(phases)-1]
	case status == StatusDoing && len(phases) > 2:
		return phases[1]
	}
	return phases[0]
}

func phaseIndex(phases []string, phase string) int {
	for i, p := range phases {
		if p == phase {
			return i
		}
	}
	return 0
}

func statusFromPhase(phases []string, phase string) TaskStatus {
	if len(phases) == 0 {
		return StatusTodo
	}
	if phase == phases[len(phases)-1] {
		return StatusDone
	}
	if phase == phases[0] {
		return StatusTodo
	}
	return StatusDoing
}

// UpdateWorkflow updates a workflow definition.
func (s *WorkflowService) UpdateWorkflow(ctx context.Context, wf WorkflowDef) error {
	phasesJSON, _ := json.Marshal(wf.Phases)
	triggersJSON, _ := json.Marshal(wf.Triggers)
	promptsJSON, _ := json.Marshal(wf.PhasePrompts)
	outputsJSON, _ := json.Marshal(wf.PhaseOutputs)
	return s.queries.UpdateWorkflow(ctx, generated.UpdateWorkflowParams{
		Phases:       string(phasesJSON),
		Triggers:     string(triggersJSON),
		PhasePrompts: string(promptsJSON),
		PhaseOutputs: string(outputsJSON),
		TaskType:     wf.TaskType,
	})
}

// CreateWorkflow creates a new custom task type with its workflow.
func (s *WorkflowService) CreateWorkflow(ctx context.Context, wf WorkflowDef) (WorkflowDef, error) {
	if wf.TaskType == "" {
		return WorkflowDef{}, fmt.Errorf("%w: task type name is required", ErrInvalidInput)
	}
	if wf.TaskType == string(TypeRoadmap) {
		return WorkflowDef{}, fmt.Errorf("%w: %q is reserved for roadmap items", ErrInvalidInput, wf.TaskType)
	}
	if len(wf.Phases) == 0 {
		wf.Phases = []string{"todo", "doing", "done"}
	}
	if wf.Triggers == nil {
		wf.Triggers = map[string]Triggers{}
	}
	if wf.PhasePrompts == nil {
		wf.PhasePrompts = map[string]string{}
	}
	if wf.PhaseOutputs == nil {
		wf.PhaseOutputs = map[string]string{}
	}
	if wf.Color == "" {
		wf.Color = "#e0e7ef"
	}

	phasesJSON, _ := json.Marshal(wf.Phases)
	triggersJSON, _ := json.Marshal(wf.Triggers)
	promptsJSON, _ := json.Marshal(wf.PhasePrompts)
	outputsJSON, _ := json.Marshal(wf.PhaseOutputs)

	row, err := s.queries.CreateWorkflow(ctx, generated.CreateWorkflowParams{
		TaskType:     wf.TaskType,
		Phases:       string(phasesJSON),
		Triggers:     string(triggersJSON),
		PhasePrompts: string(promptsJSON),
		PhaseOutputs: string(outputsJSON),
		Color:        wf.Color,
		Prefix:       wf.Prefix,
		IsBuiltin:    0,
	})
	if err != nil {
		return WorkflowDef{}, fmt.Errorf("creating workflow: %w", err)
	}
	return workflowFromRow(row), nil
}

// DeleteWorkflow removes a custom (non-builtin) task type and its workflow.
func (s *WorkflowService) DeleteWorkflow(ctx context.Context, taskType string) error {
	return s.queries.DeleteWorkflow(ctx, taskType)
}

// ValidTypeExists checks if a task type exists in the workflows table.
func (s *WorkflowService) ValidTypeExists(ctx context.Context, taskType string) bool {
	_, err := s.queries.GetWorkflow(ctx, taskType)
	return err == nil
}

func workflowFromRow(row generated.Workflow) WorkflowDef {
	wf := WorkflowDef{
		TaskType:     row.TaskType,
		Triggers:     map[string]Triggers{},
		PhasePrompts: map[string]string{},
		PhaseOutputs: map[string]string{},
		Color:        row.Color,
		Prefix:       row.Prefix,
		IsBuiltin:    row.IsBuiltin != 0,
	}
	json.Unmarshal([]byte(row.Phases), &wf.Phases)
	json.Unmarshal([]byte(row.Triggers), &wf.Triggers)
	json.Unmarshal([]byte(row.PhasePrompts), &wf.PhasePrompts)
	json.Unmarshal([]byte(row.PhaseOutputs), &wf.PhaseOutputs)
	return wf
}
