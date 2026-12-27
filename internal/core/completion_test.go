package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tomas-chudjak/kleidi-task/internal/db"
)

func finishFixture(t *testing.T, mode EnforcementMode) (*TaskService, *WorkflowService, Task) {
	t.Helper()
	ctx := context.Background()
	testDB := db.NewTestProjectDB(t)
	if err := NewConfigService(testDB).Set(ctx, "template_enforcement", string(mode)); err != nil {
		t.Fatal(err)
	}
	tasks := NewTaskService(testDB)
	task, err := tasks.Create(ctx, CreateTaskInput{Title: "dark mode", Type: TypeFeature, Source: SourceCLI})
	if err != nil {
		t.Fatal(err)
	}
	return tasks, NewWorkflowService(testDB), task
}

func wantUnfinished(t *testing.T, tasks *TaskService, id int64, err error, missing ...string) {
	t.Helper()
	if !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("want ErrInvalidInput, got %v", err)
	}
	for _, m := range missing {
		if !strings.Contains(err.Error(), m) {
			t.Errorf("error should name %q: %v", m, err)
		}
	}
	task, _ := tasks.Get(context.Background(), id)
	if task.Status == StatusDone {
		t.Error("a rejected task must not be done")
	}
}

func TestStrictFinishNeedsOutputAndNote(t *testing.T) {
	ctx := context.Background()
	tasks, _, task := finishFixture(t, EnforcementStrict)

	_, err := tasks.CompleteWith(ctx, task.ID, CompleteOptions{Source: SourceMCP})
	wantUnfinished(t, tasks, task.ID, err, "## Design", "a note")

	_, err = tasks.CompleteWith(ctx, task.ID, CompleteOptions{Source: SourceMCP, Note: "built it"})
	wantUnfinished(t, tasks, task.ID, err, "## Design")
	if notes, _ := tasks.Notes(ctx, task.ID); len(notes) != 0 {
		t.Errorf("a rejected completion must not leave its note behind: %v", notes)
	}

	design := "## Design\n\nuse tokens\n"
	if _, err := tasks.Update(ctx, task.ID, UpdateTaskInput{Description: &design}); err != nil {
		t.Fatal(err)
	}
	done, err := tasks.CompleteWith(ctx, task.ID, CompleteOptions{Source: SourceMCP, Note: "built it", Author: "a"})
	if err != nil || done.Status != StatusDone {
		t.Fatalf("complete: %v %v", done.Status, err)
	}
	if notes, _ := tasks.Notes(ctx, task.ID); len(notes) != 1 || notes[0].Author != "a" {
		t.Errorf("notes: %v", notes)
	}
}

func TestStrictFinishCoversUpdate(t *testing.T) {
	ctx := context.Background()
	tasks, _, task := finishFixture(t, EnforcementStrict)
	status, design := StatusDone, "## Design\n\nuse tokens\n"

	_, err := tasks.Update(ctx, task.ID, UpdateTaskInput{Status: &status, Source: SourceMCP})
	wantUnfinished(t, tasks, task.ID, err, "## Design", "a note")

	if _, err := tasks.AddNote(ctx, task.ID, "a", "built it"); err != nil {
		t.Fatal(err)
	}
	// The description written by the same update counts.
	if _, err := tasks.Update(ctx, task.ID, UpdateTaskInput{Status: &status, Description: &design, Source: SourceMCP}); err != nil {
		t.Fatal(err)
	}
	// Later edits of a finished task are not held to the check.
	empty := "short"
	if _, err := tasks.Update(ctx, task.ID, UpdateTaskInput{Status: &status, Description: &empty, Source: SourceMCP}); err != nil {
		t.Errorf("editing a finished task: %v", err)
	}
}

func TestStrictFinishCoversAdvance(t *testing.T) {
	ctx := context.Background()
	tasks, wf, task := finishFixture(t, EnforcementStrict)
	design := "## Design\n\nuse tokens\n"
	if _, err := tasks.Update(ctx, task.ID, UpdateTaskInput{Description: &design}); err != nil {
		t.Fatal(err)
	}
	var err error
	for i := 0; i < 10 && err == nil; i++ {
		_, err = wf.AdvanceAs(ctx, task.ID, "session")
	}
	wantUnfinished(t, tasks, task.ID, err, "a note")
	if _, err := wf.Advance(ctx, task.ID); err != nil {
		t.Errorf("a person can advance to the end: %v", err)
	}
}

func TestFinishIsLenientOutsideStrictAgents(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		mode   EnforcementMode
		source Source
		gaps   int
	}{
		{EnforcementWarn, SourceMCP, 2},
		{EnforcementOff, SourceMCP, 0},
		{EnforcementStrict, SourceCLI, 2},
		{EnforcementStrict, SourceUI, 2},
		{EnforcementStrict, SourceAPI, 2},
	} {
		tasks, _, task := finishFixture(t, tc.mode)
		done, err := tasks.CompleteWith(ctx, task.ID, CompleteOptions{Source: tc.source})
		if err != nil {
			t.Errorf("%s/%s: %v", tc.mode, tc.source, err)
			continue
		}
		if gaps, err := tasks.FinishGaps(ctx, done); err != nil || len(gaps) != tc.gaps {
			t.Errorf("%s/%s: gaps %v, %v", tc.mode, tc.source, gaps, err)
		}
	}
}

func TestCategoryUsage(t *testing.T) {
	ctx := context.Background()
	testDB := db.NewTestProjectDB(t)
	tasks, cats := NewTaskService(testDB), NewCategoryService(testDB)
	for _, c := range []string{"web", "api", "api", ""} {
		if _, err := tasks.Create(ctx, CreateTaskInput{Title: "x", Category: c, Source: SourceCLI}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []string{"docs", "web"} {
		if _, err := cats.Create(ctx, c, ""); err != nil {
			t.Fatal(err)
		}
	}
	usage, err := cats.Usage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []CategoryUsage{{"api", 2}, {"web", 1}, {"docs", 0}}
	if len(usage) != len(want) {
		t.Fatalf("got %v", usage)
	}
	for i := range want {
		if usage[i] != want[i] {
			t.Errorf("got %v, want %v", usage, want)
		}
	}
}
