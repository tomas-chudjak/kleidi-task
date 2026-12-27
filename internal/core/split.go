package core

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/tomas-chudjak/kleidi-task/internal/db/generated"
)

// ErrHasOpenChildren is returned when completing a parent whose children are
// not all done.
var ErrHasOpenChildren = fmt.Errorf("%w: task has open children", ErrInvalidInput)

// Split breaks a task into ordered child tasks — the PR-sized chunks the work
// will actually land in. Children inherit the parent's type, priority and
// category; a child with no description of its own gets the type's template
// skeleton, since the parent carries the spec and a child is a slice of it.
//
// Nesting is limited to one level: splitting a task that already has a parent
// is rejected.
func (s *TaskService) Split(ctx context.Context, parentID int64, children []ChildSpec) ([]Task, error) {
	parent, err := s.Get(ctx, parentID)
	if err != nil {
		return nil, err
	}
	if parent.IsRoadmap() {
		return nil, fmt.Errorf("%w: R%d is a roadmap item — give it steps with 'klt roadmap plan' or task_create with roadmap", ErrInvalidInput, parentID)
	}
	if parent.ParentID != nil {
		return nil, fmt.Errorf("%w: task #%d is already a child of #%d — children cannot be split further", ErrInvalidInput, parentID, *parent.ParentID)
	}
	if len(children) == 0 {
		return nil, fmt.Errorf("%w: at least one child is required", ErrInvalidInput)
	}

	for i, c := range children {
		if strings.TrimSpace(c.Title) == "" {
			return nil, fmt.Errorf("%w: child %d has an empty title", ErrInvalidInput, i+1)
		}
	}

	// Validate every child before writing, then insert them all or none.
	params := make([]generated.CreateTaskParams, len(children))
	for i, c := range children {
		description := c.Description
		if strings.TrimSpace(description) == "" {
			description = s.GetTemplateForType(ctx, string(parent.Type))
		}
		params[i], err = s.prepareCreate(ctx, CreateTaskInput{
			Title:       strings.TrimSpace(c.Title),
			Description: description,
			Type:        parent.Type,
			Priority:    parent.Priority,
			Category:    parent.Category,
			Source:      parent.Source,
		})
		if err != nil {
			return nil, fmt.Errorf("child %q: %w", c.Title, err)
		}
	}

	parentRef := sql.NullInt64{Int64: parentID, Valid: true}
	var created []Task
	err = s.inTx(ctx, func(q *generated.Queries) error {
		order, err := q.MaxChildOrder(ctx, parentRef)
		if err != nil {
			return fmt.Errorf("getting child order: %w", err)
		}
		for _, p := range params {
			order++
			row, err := q.CreateTask(ctx, p)
			if err != nil {
				return fmt.Errorf("creating child %q: %w", p.Title, err)
			}
			if err := q.SetTaskParent(ctx, generated.SetTaskParentParams{
				ParentID:   parentRef,
				ChildOrder: order,
				ID:         row.ID,
			}); err != nil {
				return fmt.Errorf("linking child #%d: %w", row.ID, err)
			}
			child := taskFromRow(row)
			child.ParentID = &parentID
			child.ChildOrder = order
			created = append(created, child)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return created, nil
}

// Children returns a parent's child tasks in the order they should land.
func (s *TaskService) Children(ctx context.Context, parentID int64) ([]Task, error) {
	rows, err := s.queries.ListChildren(ctx, sql.NullInt64{Int64: parentID, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("listing children of #%d: %w", parentID, err)
	}
	tasks := tasksFromRows(rows)
	s.attachRelations(ctx, tasks)
	return tasks, nil
}

// attachChildProgress fills ChildTotal and ChildDone on any task in the slice
// that has children. One query covers the whole page.
func (s *TaskService) attachChildProgress(ctx context.Context, tasks []Task) {
	if len(tasks) == 0 {
		return
	}

	rows, err := s.queries.ListChildProgress(ctx)
	if err != nil || len(rows) == 0 {
		return
	}

	type progress struct{ total, done int64 }
	byParent := make(map[int64]progress, len(rows))
	for _, r := range rows {
		if !r.ParentID.Valid {
			continue
		}
		byParent[r.ParentID.Int64] = progress{total: r.Total, done: r.Done}
	}

	for i := range tasks {
		if p, ok := byParent[tasks[i].ID]; ok {
			tasks[i].ChildTotal = p.total
			tasks[i].ChildDone = p.done
		}
	}
}
