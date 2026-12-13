package core

import (
	"context"
	"os"
	"path/filepath"
	"time"
)

// StaleAfter is how long an open task can go without a change before it counts
// as forgotten.
const StaleAfter = 60 * 24 * time.Hour

// ProjectOverview is one project's unfinished work in numbers.
type ProjectOverview struct {
	Project Project `json:"project"`
	// Missing is set when the project's database is gone. The counts are zero then.
	Missing bool `json:"missing,omitempty"`
	// Error says why the project could not be read. The counts are zero then.
	Error   string `json:"error,omitempty"`
	Todo    int64  `json:"todo"`
	Doing   int64  `json:"doing"`
	Blocked int64  `json:"blocked"`
	Stale   int64  `json:"stale"`
	// Next is the task to pick up first, nil when nothing is ready.
	Next *Task `json:"next,omitempty"`
}

// HasDatabase reports whether the project's task database still exists.
func (p Project) HasDatabase() bool {
	info, err := os.Stat(filepath.Join(p.Path, ".tasks", "tasks.db"))
	return err == nil && info.Mode().IsRegular()
}

// Overview summarizes the unfinished work of every registered project.
func (s *ProjectService) Overview(ctx context.Context) ([]ProjectOverview, error) {
	projects, err := s.List()
	if err != nil {
		return nil, err
	}
	result := make([]ProjectOverview, 0, len(projects))
	for _, p := range projects {
		if !p.HasDatabase() {
			result = append(result, ProjectOverview{Project: p, Missing: true})
			continue
		}
		var brief Brief
		tasks, err := s.TaskServiceFor(p.Path)
		if err == nil {
			brief, err = tasks.Brief(ctx, 1)
		}
		if err != nil {
			// One damaged project must not hide the others.
			result = append(result, ProjectOverview{Project: p, Error: err.Error()})
			continue
		}
		o := ProjectOverview{Project: p, Todo: brief.Todo, Doing: int64(len(brief.Doing)), Blocked: int64(len(brief.Blocked)), Stale: brief.Stale}
		if len(brief.Ready) > 0 {
			o.Next = &brief.Ready[0]
		}
		result = append(result, o)
	}
	return result, nil
}

// Brief is what a new session needs to know about a project.
type Brief struct {
	Todo    int64  `json:"todo"`
	Doing   []Task `json:"doing"`
	Ready   []Task `json:"ready"`
	Blocked []Task `json:"blocked"`
	// Stale counts open tasks without a change for StaleAfter.
	Stale int64 `json:"stale"`
}

// Brief collects the open work of a project, with at most ready tasks to pick
// up next.
func (s *TaskService) Brief(ctx context.Context, ready int64) (Brief, error) {
	open, err := s.List(ctx, ListTasksFilter{Status: "todo,doing", Limit: 100000})
	if err != nil {
		return Brief{}, err
	}
	var b Brief
	for _, t := range open {
		if t.Status == StatusDoing {
			b.Doing = append(b.Doing, t)
		} else {
			b.Todo++
		}
		if t.IsBlocked() {
			b.Blocked = append(b.Blocked, t)
		}
		if time.Since(t.UpdatedAt) > StaleAfter {
			b.Stale++
		}
	}
	b.Ready, err = s.Ready(ctx, ready, ClaimOptions{})
	return b, err
}
