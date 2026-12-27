package core

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/tomas-chudjak/kleidi-task/internal/db/generated"
)

// TypeRoadmap marks a roadmap item: a high-level goal, or just an idea. Its
// children are the tasks that fulfil it, its steps. It is not work by itself, so
// task lists, counts and the search for the next task leave it out, and it is
// missing from ValidTaskTypes: only the functions in this file create one.
const TypeRoadmap TaskType = "roadmap"

// ErrUserCloses is returned when anything but the user closes a roadmap item.
var ErrUserCloses = fmt.Errorf("%w: only the user closes a roadmap item, with 'klt roadmap close' or in the web UI", ErrInvalidInput)

// IsRoadmap reports whether the task is a roadmap item.
func (t Task) IsRoadmap() bool { return t.Type == TypeRoadmap }

// ReadyToClose reports whether every step of a roadmap item is done. It stays
// open until the user decides that the goal is met.
func (t Task) ReadyToClose() bool {
	return t.IsRoadmap() && t.Status != StatusDone && t.ChildTotal > 0 && t.ChildDone == t.ChildTotal
}

// AddRoadmapItem records a goal or an idea. The title is enough.
func (s *TaskService) AddRoadmapItem(ctx context.Context, input CreateTaskInput) (Task, error) {
	params, err := roadmapParams(ctx, input)
	if err != nil {
		return Task{}, err
	}
	row, err := s.queries.CreateTask(ctx, params)
	if err != nil {
		return Task{}, fmt.Errorf("creating roadmap item: %w", err)
	}
	return taskFromRow(row), nil
}

func roadmapParams(ctx context.Context, input CreateTaskInput) (generated.CreateTaskParams, error) {
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return generated.CreateTaskParams{}, fmt.Errorf("%w: title is required", ErrInvalidInput)
	}
	return generated.CreateTaskParams{
		Type:        string(TypeRoadmap),
		Title:       title,
		Description: toNullString(input.Description),
		Status:      string(StatusTodo),
		Priority:    input.Priority,
		Source:      string(input.Source),
		CreatedBy:   userIDFromContext(ctx),
		Category:    toNullString(input.Category),
	}, nil
}

// Roadmap returns the roadmap items: goals with steps first, then ideas, each
// by priority. Closed ones come last, and only when asked for.
func (s *TaskService) Roadmap(ctx context.Context, closed bool) ([]Task, error) {
	rows, err := s.queries.ListRoadmap(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing the roadmap: %w", err)
	}
	items := tasksFromRows(rows)
	if !closed {
		items = slices.DeleteFunc(items, func(t Task) bool { return t.Status == StatusDone })
	}
	s.attachRelations(ctx, items)
	rank := func(t Task) int {
		switch {
		case t.Status == StatusDone:
			return 2
		case t.ChildTotal == 0:
			return 1
		}
		return 0
	}
	slices.SortStableFunc(items, func(a, b Task) int { return rank(a) - rank(b) })
	return items, nil
}

// PlanSteps creates tasks as steps of a roadmap item. Either all of them are
// created or none.
func (s *TaskService) PlanSteps(ctx context.Context, itemID int64, steps []CreateTaskInput) ([]Task, error) {
	if len(steps) == 0 {
		return nil, fmt.Errorf("%w: at least one step is required", ErrInvalidInput)
	}
	params := make([]generated.CreateTaskParams, len(steps))
	for i, step := range steps {
		p, err := s.prepareCreate(ctx, step)
		if err != nil {
			return nil, fmt.Errorf("step %q: %w", step.Title, err)
		}
		params[i] = p
	}

	ids := make([]int64, 0, len(steps))
	err := s.inTx(ctx, func(q *generated.Queries) error {
		for _, p := range params {
			row, err := q.CreateTask(ctx, p)
			if err != nil {
				return fmt.Errorf("creating step %q: %w", p.Title, err)
			}
			if err := linkStep(ctx, q, itemID, row); err != nil {
				return err
			}
			ids = append(ids, row.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.getAll(ctx, ids)
}

// LinkSteps makes existing tasks steps of a roadmap item. Either all of them
// are linked or none.
func (s *TaskService) LinkSteps(ctx context.Context, itemID int64, taskIDs []int64) ([]Task, error) {
	err := s.inTx(ctx, func(q *generated.Queries) error {
		for _, id := range taskIDs {
			row, err := getTaskRow(ctx, q, id)
			if err != nil {
				return err
			}
			if err := linkStep(ctx, q, itemID, row); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.getAll(ctx, taskIDs)
}

// UnlinkSteps turns steps back into tasks of their own.
func (s *TaskService) UnlinkSteps(ctx context.Context, taskIDs []int64) error {
	return s.inTx(ctx, func(q *generated.Queries) error {
		for _, id := range taskIDs {
			row, err := getTaskRow(ctx, q, id)
			if err != nil {
				return err
			}
			if err := unlinkStep(ctx, q, row); err != nil {
				return err
			}
		}
		return nil
	})
}

// CloseRoadmapItem closes an item on the user's decision. Entry points must not
// offer it to agents.
func (s *TaskService) CloseRoadmapItem(ctx context.Context, id int64) (Task, error) {
	item, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if !item.IsRoadmap() {
		return Task{}, fmt.Errorf("%w: #%d is a %s, not a roadmap item", ErrInvalidInput, id, item.Type)
	}
	return s.CompleteWith(ctx, id, CompleteOptions{userCloses: true})
}

func (s *TaskService) getAll(ctx context.Context, ids []int64) ([]Task, error) {
	tasks := make([]Task, len(ids))
	for i, id := range ids {
		var err error
		if tasks[i], err = s.Get(ctx, id); err != nil {
			return nil, err
		}
	}
	return tasks, nil
}

// linkStep puts a task under a roadmap item, moving it from another one.
func linkStep(ctx context.Context, q *generated.Queries, itemID int64, task generated.Task) error {
	item, err := getTaskRow(ctx, q, itemID)
	if err != nil {
		return err
	}
	switch {
	case item.Type != string(TypeRoadmap):
		return fmt.Errorf("%w: #%d is a %s, not a roadmap item", ErrInvalidInput, itemID, item.Type)
	case item.Status == string(StatusDone):
		return fmt.Errorf("%w: roadmap item R%d is closed", ErrInvalidInput, itemID)
	case task.Type == string(TypeRoadmap):
		return fmt.Errorf("%w: R%d is a roadmap item itself", ErrInvalidInput, task.ID)
	case task.ParentID.Valid && task.ParentID.Int64 == itemID:
		return nil
	}
	if task.ParentID.Valid {
		parent, err := getTaskRow(ctx, q, task.ParentID.Int64)
		if err != nil {
			return err
		}
		if parent.Type != string(TypeRoadmap) {
			return fmt.Errorf("%w: #%d is a child of #%d and cannot be a step on its own", ErrInvalidInput, task.ID, parent.ID)
		}
	}
	children, err := q.ListChildren(ctx, sql.NullInt64{Int64: task.ID, Valid: true})
	if err != nil {
		return fmt.Errorf("listing children of #%d: %w", task.ID, err)
	}
	if len(children) > 0 {
		return fmt.Errorf("%w: #%d is split into child tasks and nesting is limited to one level", ErrInvalidInput, task.ID)
	}

	parentRef := sql.NullInt64{Int64: itemID, Valid: true}
	order, err := q.MaxChildOrder(ctx, parentRef)
	if err != nil {
		return fmt.Errorf("getting step order: %w", err)
	}
	if err := q.SetTaskParent(ctx, generated.SetTaskParentParams{ParentID: parentRef, ChildOrder: order + 1, ID: task.ID}); err != nil {
		return fmt.Errorf("linking #%d: %w", task.ID, err)
	}
	return nil
}

func unlinkStep(ctx context.Context, q *generated.Queries, task generated.Task) error {
	if task.ParentID.Valid {
		parent, err := getTaskRow(ctx, q, task.ParentID.Int64)
		if err != nil {
			return err
		}
		if parent.Type == string(TypeRoadmap) {
			if err := q.SetTaskParent(ctx, generated.SetTaskParentParams{ID: task.ID}); err != nil {
				return fmt.Errorf("unlinking #%d: %w", task.ID, err)
			}
			return nil
		}
	}
	return fmt.Errorf("%w: #%d is not a step of a roadmap item", ErrInvalidInput, task.ID)
}

// rejectRoadmap stops an action that only makes sense for work.
func rejectRoadmap(row generated.Task, action string) error {
	if row.Type == string(TypeRoadmap) {
		return fmt.Errorf("%w: R%d is a roadmap item and cannot be %s — do that with its steps", ErrInvalidInput, row.ID, action)
	}
	return nil
}
