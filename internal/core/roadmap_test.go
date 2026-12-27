package core

import (
	"context"
	"errors"
	"testing"

	"github.com/tomas-chudjak/kleidi-task/internal/db"
)

func roadmapFixture(t *testing.T) (*TaskService, *WorkflowService, Task) {
	t.Helper()
	testDB := db.NewTestProjectDB(t)
	tasks := NewTaskService(testDB)
	tasks.SetTemplates(NewTemplateService(testDB))
	item, err := tasks.AddRoadmapItem(context.Background(), CreateTaskInput{Title: "Launch", Source: SourceCLI})
	if err != nil {
		t.Fatal(err)
	}
	return tasks, NewWorkflowService(testDB), item
}

func mustPlan(t *testing.T, tasks *TaskService, item int64, titles ...string) []Task {
	t.Helper()
	steps := make([]CreateTaskInput, len(titles))
	for i, title := range titles {
		steps[i] = CreateTaskInput{Title: title, Source: SourceCLI}
	}
	created, err := tasks.PlanSteps(context.Background(), item, steps)
	if err != nil {
		t.Fatal(err)
	}
	return created
}

func TestRoadmapStaysOutOfTheWork(t *testing.T) {
	ctx := context.Background()
	tasks, _, item := roadmapFixture(t)

	if list, _ := tasks.List(ctx, ListTasksFilter{}); len(list) != 0 {
		t.Errorf("the task list holds %v", list)
	}
	if list, _ := tasks.List(ctx, ListTasksFilter{Type: "roadmap"}); len(list) != 1 {
		t.Errorf("asking for the type should find it: %v", list)
	}
	if stats, _ := tasks.Stats(ctx); stats.Todo != 0 {
		t.Errorf("counted as a task: %+v", stats)
	}
	if ready, _ := tasks.Ready(ctx, 10, ClaimOptions{}); len(ready) != 0 {
		t.Errorf("offered as work: %v", ready)
	}
	if _, ok, _ := tasks.ClaimNext(ctx, ClaimOptions{Owner: "a"}); ok {
		t.Error("claimed as the next task")
	}
	step := mustPlan(t, tasks, item.ID, "page")[0]
	if step.RoadmapID != item.ID || step.ChildOrder != 1 {
		t.Errorf("step: %+v", step)
	}
	if ready, _ := tasks.Ready(ctx, 10, ClaimOptions{}); len(ready) != 1 || ready[0].ID != step.ID {
		t.Errorf("steps are ordinary work: %v", ready)
	}
}

func TestRoadmapItemRejectsWorkActions(t *testing.T) {
	ctx := context.Background()
	tasks, wf, item := roadmapFixture(t)
	other, err := tasks.Create(ctx, CreateTaskInput{Title: "x", Source: SourceCLI})
	if err != nil {
		t.Fatal(err)
	}
	bug, roadmap := TypeBug, TypeRoadmap
	for name, action := range map[string]func() error{
		"claim":          func() error { _, err := tasks.Claim(ctx, item.ID, ClaimOptions{Owner: "a", Force: true}); return err },
		"split":          func() error { _, err := tasks.Split(ctx, item.ID, []ChildSpec{{Title: "a"}}); return err },
		"advance":        func() error { _, err := wf.Advance(ctx, item.ID); return err },
		"depend":         func() error { _, err := tasks.AddDependencies(ctx, item.ID, []int64{other.ID}); return err },
		"be depended on": func() error { _, err := tasks.AddDependencies(ctx, other.ID, []int64{item.ID}); return err },
		"change type":    func() error { _, err := tasks.Update(ctx, item.ID, UpdateTaskInput{Type: &bug}); return err },
		"become one":     func() error { _, err := tasks.Update(ctx, other.ID, UpdateTaskInput{Type: &roadmap}); return err },
		"create directly": func() error {
			_, err := tasks.Create(ctx, CreateTaskInput{Title: "y", Type: TypeRoadmap, Source: SourceCLI})
			return err
		},
		"reserve type":   func() error { _, err := wf.CreateWorkflow(ctx, WorkflowDef{TaskType: "roadmap"}); return err },
		"nest":           func() error { _, err := tasks.LinkSteps(ctx, item.ID, []int64{item.ID}); return err },
		"link to a task": func() error { _, err := tasks.LinkSteps(ctx, other.ID, []int64{item.ID}); return err },
	} {
		if err := action(); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestOnlyTheUserClosesARoadmapItem(t *testing.T) {
	ctx := context.Background()
	tasks, _, item := roadmapFixture(t)
	step := mustPlan(t, tasks, item.ID, "page")[0]

	if _, err := tasks.CloseRoadmapItem(ctx, item.ID); !errors.Is(err, ErrHasOpenChildren) {
		t.Errorf("closing with an open step: %v", err)
	}
	if _, err := tasks.Complete(ctx, step.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := tasks.Get(ctx, item.ID)
	if got.Status == StatusDone || !got.ReadyToClose() {
		t.Errorf("the last step must not close the item: %+v", got)
	}

	done := StatusDone
	for _, source := range []Source{SourceMCP, SourceCLI, SourceAPI, ""} {
		if _, err := tasks.CompleteWith(ctx, item.ID, CompleteOptions{Source: source, Note: "n"}); !errors.Is(err, ErrUserCloses) {
			t.Errorf("complete from %q: %v", source, err)
		}
		if _, err := tasks.Update(ctx, item.ID, UpdateTaskInput{Status: &done, Source: source}); !errors.Is(err, ErrUserCloses) {
			t.Errorf("update from %q: %v", source, err)
		}
	}
	if _, err := tasks.CloseRoadmapItem(ctx, step.ID); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("a task is not a roadmap item: %v", err)
	}
	if _, err := tasks.CloseRoadmapItem(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	if open, _ := tasks.Roadmap(ctx, false); len(open) != 0 {
		t.Errorf("open: %v", open)
	}
	if all, _ := tasks.Roadmap(ctx, true); len(all) != 1 {
		t.Errorf("all: %v", all)
	}
	if _, err := tasks.PlanSteps(ctx, item.ID, []CreateTaskInput{{Title: "late", Source: SourceCLI}}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("planning a closed item: %v", err)
	}
	if list, _ := tasks.List(ctx, ListTasksFilter{}); len(list) != 1 {
		t.Errorf("a rejected step must not leave a task behind: %v", list)
	}
}

func TestDeletingARoadmapItemKeepsItsSteps(t *testing.T) {
	ctx := context.Background()
	tasks, _, item := roadmapFixture(t)
	step := mustPlan(t, tasks, item.ID, "page")[0]
	if err := tasks.Delete(ctx, item.ID); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("got %v", err)
	}
	if err := tasks.UnlinkSteps(ctx, []int64{step.ID}); err != nil {
		t.Fatal(err)
	}
	if err := tasks.Delete(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := tasks.Get(ctx, step.ID); err != nil || got.ParentID != nil {
		t.Errorf("step: %+v, %v", got, err)
	}
}

func TestLinkingSteps(t *testing.T) {
	ctx := context.Background()
	tasks, _, item := roadmapFixture(t)
	second, _ := tasks.AddRoadmapItem(ctx, CreateTaskInput{Title: "Team", Priority: 3, Source: SourceCLI})
	a, _ := tasks.Create(ctx, CreateTaskInput{Title: "a", Source: SourceCLI})
	parent, _ := tasks.Create(ctx, CreateTaskInput{Title: "parent", Source: SourceCLI})
	children, err := tasks.Split(ctx, parent.ID, []ChildSpec{{Title: "child"}})
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []int64{parent.ID, children[0].ID} {
		if _, err := tasks.LinkSteps(ctx, item.ID, []int64{a.ID, id}); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("linking #%d: %v", id, err)
		}
	}
	if got, _ := tasks.Get(ctx, a.ID); got.ParentID != nil {
		t.Error("a failed link must not link the others")
	}

	// An item with steps goes before an idea, even one with a higher priority.
	for _, target := range []int64{second.ID, item.ID} {
		if _, err := tasks.Update(ctx, a.ID, UpdateTaskInput{RoadmapID: &target}); err != nil {
			t.Fatal(err)
		}
	}
	items, _ := tasks.Roadmap(ctx, false)
	if len(items) != 2 || items[0].ID != item.ID || items[0].ChildTotal != 1 || items[1].ChildTotal != 0 {
		t.Errorf("after moving the step: %+v", items)
	}
	none := int64(0)
	if got, err := tasks.Update(ctx, a.ID, UpdateTaskInput{RoadmapID: &none}); err != nil || got.ParentID != nil {
		t.Errorf("detaching: %+v, %v", got, err)
	}
	if _, err := tasks.Update(ctx, children[0].ID, UpdateTaskInput{RoadmapID: &none}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("a child task is not a step: %v", err)
	}
}

func TestImportKeepsRoadmapItems(t *testing.T) {
	ctx := context.Background()
	tasks, _, _ := roadmapFixture(t)
	created, skipped, err := ImportTasks(ctx, tasks, []Task{{Title: "Launch", Type: TypeRoadmap}, {Title: "Team", Type: TypeRoadmap}}, SourceCLI)
	if err != nil || created != 1 || skipped != 1 {
		t.Errorf("created %d, skipped %d, %v", created, skipped, err)
	}
	if items, _ := tasks.Roadmap(ctx, false); len(items) != 2 {
		t.Errorf("items: %v", items)
	}
}
