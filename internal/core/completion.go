package core

import (
	"context"
	"fmt"
	"strings"

	"github.com/tomas-chudjak/kleidi-task/internal/db/generated"
)

// CompleteOptions says who finishes a task and what they leave behind.
type CompleteOptions struct {
	// Note is added to the work log together with the completion.
	Note   string
	Author string
	// Source decides whether the finish check applies: only agents are held to it.
	Source Source
	// userCloses is set by CloseRoadmapItem only.
	userCloses bool
}

// Complete marks a task as done on behalf of a person.
func (s *TaskService) Complete(ctx context.Context, id int64) (Task, error) {
	return s.CompleteWith(ctx, id, CompleteOptions{})
}

// CompleteWith marks a task as done. The note is stored only if that succeeds.
func (s *TaskService) CompleteWith(ctx context.Context, id int64, opts CompleteOptions) (Task, error) {
	mode := s.finishMode(ctx, opts.Source)
	err := s.inTx(ctx, func(q *generated.Queries) error {
		existing, err := getTaskRow(ctx, q, id)
		if err != nil {
			return err
		}
		if existing.Type == string(TypeRoadmap) && !opts.userCloses && opts.Source != SourceUI {
			return ErrUserCloses
		}
		if err := requireNoOpenChildren(ctx, q, id); err != nil {
			return err
		}
		if note := strings.TrimSpace(opts.Note); note != "" {
			if _, err := q.InsertTaskNote(ctx, generated.InsertTaskNoteParams{TaskID: id, Author: opts.Author, Body: note}); err != nil {
				return fmt.Errorf("adding note to task %d: %w", id, err)
			}
		}
		if existing.Status != string(StatusDone) {
			if err := requireFinished(ctx, q, mode, id, existing.Type, existing.Description.String); err != nil {
				return err
			}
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
	return s.Get(ctx, id)
}

// FinishGaps names what an agent should have left behind on a finished task and
// did not. It is empty when the project turned enforcement off.
func (s *TaskService) FinishGaps(ctx context.Context, task Task) ([]string, error) {
	if s.finishMode(ctx, SourceMCP) == EnforcementOff {
		return nil, nil
	}
	return finishGaps(ctx, s.queries, task.ID, string(task.Type), task.Description)
}

// finishMode returns how the finish check treats a caller. People are never
// held to it, just as they are never held to the template.
func (s *TaskService) finishMode(ctx context.Context, source Source) EnforcementMode {
	if source != SourceMCP {
		return EnforcementOff
	}
	return s.config.EnforcementMode(ctx)
}

// requireFinished rejects finishing a task in strict mode while something is
// missing. Every way to finish a task has to call it: agents rarely walk the
// phases, so a check on advancing alone is one they never meet.
func requireFinished(ctx context.Context, q *generated.Queries, mode EnforcementMode, id int64, taskType, description string) error {
	if mode != EnforcementStrict {
		return nil
	}
	gaps, err := finishGaps(ctx, q, id, taskType, description)
	if err != nil || len(gaps) == 0 {
		return err
	}
	return fmt.Errorf("%w: task #%d cannot be finished yet, it is missing %s — write a section with task_update (section, section_content), and pass the note to task_complete or add it with task_note",
		ErrInvalidInput, id, strings.Join(gaps, " and "))
}

func finishGaps(ctx context.Context, q *generated.Queries, id int64, taskType, description string) ([]string, error) {
	wf, err := workflowDef(ctx, q, taskType)
	if err != nil {
		return nil, err
	}
	var gaps []string
	for _, phase := range wf.Phases {
		if section := wf.PhaseOutputs[phase]; section != "" && !HasSectionContent(description, section) {
			gaps = append(gaps, fmt.Sprintf("the outcome of phase %q under %q", phase, "## "+section))
		}
	}
	notes, err := q.ListTaskNotes(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("listing notes of task %d: %w", id, err)
	}
	if len(notes) == 0 {
		gaps = append(gaps, "a note on what was done")
	}
	return gaps, nil
}
