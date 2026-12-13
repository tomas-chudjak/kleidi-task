package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tomas-chudjak/kleidi-task/internal/db"
)

func agentFixture(t *testing.T) (*TaskService, *WorkflowService, context.Context) {
	t.Helper()
	testDB := db.NewTestProjectDB(t)
	return NewTaskService(testDB), NewWorkflowService(testDB), context.Background()
}

func mustCreate(t *testing.T, svc *TaskService, title string, change ...func(*CreateTaskInput)) Task {
	t.Helper()
	input := CreateTaskInput{Title: title, Source: SourceMCP}
	for _, c := range change {
		c(&input)
	}
	task, err := svc.Create(context.Background(), input)
	if err != nil {
		t.Fatalf("creating %q: %v", title, err)
	}
	return task
}

func ptr[T any](v T) *T { return &v }

func TestConcurrentClaimHasOneWinner(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "contested")

	var wg sync.WaitGroup
	results := make([]error, 10)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = svc.Claim(ctx, task.ID, ClaimOptions{Owner: fmt.Sprintf("session-%d", i)})
		}()
	}
	wg.Wait()

	winners := 0
	for _, err := range results {
		if err == nil {
			winners++
		} else if !errors.Is(err, ErrConflict) {
			t.Errorf("unexpected error: %v", err)
		}
	}
	if winners != 1 {
		t.Errorf("expected one winner, got %d", winners)
	}
}

func TestConcurrentClaimNextNeverSharesATask(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	for i := 0; i < 10; i++ {
		mustCreate(t, svc, fmt.Sprintf("task %d", i))
	}
	var wg sync.WaitGroup
	ids := make([]int64, 10)
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task, ok, err := svc.ClaimNext(ctx, ClaimOptions{Owner: fmt.Sprintf("session-%d", i)})
			if err != nil || !ok {
				t.Errorf("claim next: ok=%v err=%v", ok, err)
			}
			ids[i] = task.ID
		}()
	}
	wg.Wait()
	seen := map[int64]bool{}
	for _, id := range ids {
		if seen[id] {
			t.Errorf("task #%d was handed out twice", id)
		}
		seen[id] = true
	}
	if _, ok, err := svc.ClaimNext(ctx, ClaimOptions{Owner: "late"}); ok || err != nil {
		t.Errorf("nothing should be left: ok=%v err=%v", ok, err)
	}
}

func TestClaimRules(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "one")

	claimed, err := svc.Claim(ctx, task.ID, ClaimOptions{Owner: "a"})
	if err != nil || claimed.Status != StatusDoing || claimed.ClaimedBy != "a" {
		t.Fatalf("claim: %+v %v", claimed, err)
	}
	if _, err := svc.Claim(ctx, task.ID, ClaimOptions{Owner: "a"}); err != nil {
		t.Errorf("claiming again by the same session should work: %v", err)
	}
	if got, err := svc.Claim(ctx, task.ID, ClaimOptions{Owner: "b", Force: true}); err != nil || got.ClaimedBy != "b" {
		t.Errorf("forced claim: %+v %v", got, err)
	}

	// A claim without activity for longer than the TTL no longer protects.
	if _, err := svc.db.Exec("DROP TRIGGER tasks_after_update"); err != nil {
		t.Fatal(err)
	}
	svc.db.Exec("UPDATE tasks SET updated_at = datetime('now', '-3 hours')")
	svc.db.Exec("UPDATE task_claims SET claimed_at = datetime('now', '-3 hours')")
	if _, err := svc.AddNote(ctx, task.ID, "b", "still here"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Claim(ctx, task.ID, ClaimOptions{Owner: "c"}); !errors.Is(err, ErrConflict) {
		t.Errorf("a recent note should keep the claim alive, got %v", err)
	}
	svc.db.Exec("UPDATE tasks SET updated_at = datetime('now', '-3 hours')")
	if got, err := svc.Claim(ctx, task.ID, ClaimOptions{Owner: "c"}); err != nil || got.ClaimedBy != "c" {
		t.Errorf("stale claim should be taken over: %+v %v", got, err)
	}

	released, err := svc.Update(ctx, task.ID, UpdateTaskInput{Status: ptr(StatusTodo)})
	if err != nil || released.ClaimedBy != "" {
		t.Errorf("going back to todo should release: %+v %v", released, err)
	}
	if _, err := svc.Complete(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Claim(ctx, task.ID, ClaimOptions{Owner: "a"}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("a finished task cannot be claimed, got %v", err)
	}
}

func TestParallelNotesAreAllKept(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "log")
	var wg sync.WaitGroup
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.AddNote(ctx, task.ID, "a", fmt.Sprintf("note %d", i)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if notes, _ := svc.Notes(ctx, task.ID); len(notes) != 30 {
		t.Errorf("expected 30 notes, got %d", len(notes))
	}
	if _, err := svc.AddNote(ctx, task.ID, "a", "  "); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("empty note: %v", err)
	}
	if _, err := svc.AddNote(ctx, 999, "a", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing task: %v", err)
	}
}

func TestExpectedVersionProtectsNewerText(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "spec", func(i *CreateTaskInput) { i.Description = "first" })
	read, _ := svc.Get(ctx, task.ID)
	if read.Version != 1 {
		t.Fatalf("new task should be version 1, got %d", read.Version)
	}

	if _, err := svc.Update(ctx, task.ID, UpdateTaskInput{Description: ptr("second"), ExpectedVersion: ptr(read.Version)}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Update(ctx, task.ID, UpdateTaskInput{Description: ptr("stale"), Priority: ptr(int64(9)), ExpectedVersion: ptr(read.Version)})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict, got %v", err)
	}
	got, _ := svc.Get(ctx, task.ID)
	if got.Description != "second" || got.Priority != 0 || got.Version != 2 {
		t.Errorf("rejected update changed the task: %+v", got)
	}

	// Anything but the text leaves the version alone.
	if got, _ = svc.Update(ctx, task.ID, UpdateTaskInput{Status: ptr(StatusDoing)}); got.Version != 2 {
		t.Errorf("status change moved the version to %d", got.Version)
	}
}

func TestRevertBringsBackOverwrittenText(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "title", func(i *CreateTaskInput) { i.Description = "valuable" })
	if _, err := svc.Update(ctx, task.ID, UpdateTaskInput{Description: ptr("oops")}); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Revert(ctx, task.ID, 1)
	if err != nil || got.Description != "valuable" {
		t.Fatalf("revert: %q %v", got.Description, err)
	}
	revisions, _ := svc.Revisions(ctx, task.ID)
	if len(revisions) != 2 || revisions[1].Description != "oops" {
		t.Errorf("the replaced text should be kept too: %+v", revisions)
	}
	if _, err := svc.Revert(ctx, task.ID, 99); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown version: %v", err)
	}
}

func TestSectionUpdateLeavesTheRestAlone(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "spec", func(i *CreateTaskInput) { i.Description = "## Problem\n\nslow\n\n## Design\n\nold\n" })
	got, err := svc.Update(ctx, task.ID, UpdateTaskInput{Section: &SectionEdit{Heading: "## Design", Content: ptr("new")}})
	if err != nil {
		t.Fatal(err)
	}
	if SectionContent(got.Description, "Problem") != "slow" || SectionContent(got.Description, "Design") != "new" {
		t.Errorf("unexpected description: %q", got.Description)
	}
	if _, err := svc.Update(ctx, task.ID, UpdateTaskInput{Description: ptr("x"), Section: &SectionEdit{Heading: "Design"}}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("both at once: %v", err)
	}
}

func TestDeletedTaskCanBeRestoredWhole(t *testing.T) {
	svc, wf, ctx := agentFixture(t)
	parent := mustCreate(t, svc, "parent", func(i *CreateTaskInput) { i.Description = "text"; i.Category = "be"; i.Priority = 4 })
	children, err := svc.Split(ctx, parent.ID, []ChildSpec{{Title: "child"}})
	if err != nil {
		t.Fatal(err)
	}
	blocker := mustCreate(t, svc, "blocker")
	svc.AddNote(ctx, parent.ID, "a", "a note")
	if _, err := svc.AddDependencies(ctx, parent.ID, []int64{blocker.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := wf.Advance(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	before, _ := svc.Detail(ctx, parent.ID)

	if err := svc.Delete(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	if deleted, _ := svc.Deleted(ctx); len(deleted) != 2 {
		t.Fatalf("parent and child should both be restorable, got %+v", deleted)
	}
	if _, err := svc.Restore(ctx, children[0].ID); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("a child restored before its parent would lose the link: %v", err)
	}
	if _, err := svc.Restore(ctx, parent.ID); err != nil {
		t.Fatal(err)
	}
	if history, _ := wf.GetHistory(ctx, parent.ID); len(history) != 1 {
		t.Errorf("expected the workflow history back, got %+v", history)
	}
	if child, err := svc.Get(ctx, children[0].ID); err != nil || child.ParentID == nil || *child.ParentID != parent.ID {
		t.Fatalf("child: %+v %v", child, err)
	}
	after, _ := svc.Detail(ctx, parent.ID)
	if fmt.Sprintf("%+v", plain(before)) != fmt.Sprintf("%+v", plain(after)) {
		t.Errorf("restore changed the task\nbefore %+v\nafter  %+v", plain(before), plain(after))
	}
	if _, err := svc.Restore(ctx, parent.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("restoring twice: %v", err)
	}
	// Full-text search has to know the restored row as well.
	if found, err := svc.Search(ctx, "parent", 10); err != nil || len(found) != 1 {
		t.Errorf("search after restore: %v %v", found, err)
	}
}

// plain reduces a detail to comparable values.
func plain(d TaskDetail) []string {
	out := []string{d.Task.Title, d.Task.Description, d.Task.Category, string(d.Task.Status), fmt.Sprint(d.Task.Priority, d.Task.CreatedAt, d.Task.BlockedBy, d.Task.Version, d.Task.ChildTotal)}
	for _, n := range d.Notes {
		out = append(out, n.Body)
	}
	return out
}

func TestDependencies(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	a, b, c := mustCreate(t, svc, "a"), mustCreate(t, svc, "b"), mustCreate(t, svc, "c")

	if got, err := svc.AddDependencies(ctx, b.ID, []int64{a.ID}); err != nil || !got.IsBlocked() {
		t.Fatalf("b should be blocked: %+v %v", got, err)
	}
	if _, err := svc.AddDependencies(ctx, c.ID, []int64{b.ID}); err != nil {
		t.Fatal(err)
	}
	_, err := svc.AddDependencies(ctx, a.ID, []int64{c.ID})
	if !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("cycle should be rejected: %v", err)
	}
	if _, err := svc.AddDependencies(ctx, a.ID, []int64{a.ID}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("self dependency: %v", err)
	}

	ready, _ := svc.Ready(ctx, 10, ClaimOptions{})
	if len(ready) != 1 || ready[0].ID != a.ID {
		t.Errorf("only a is ready, got %+v", ready)
	}
	if _, err := svc.Claim(ctx, b.ID, ClaimOptions{Owner: "x"}); !errors.Is(err, ErrConflict) {
		t.Errorf("blocked task should not be claimable: %v", err)
	}

	if _, err := svc.Complete(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if unblocked, _ := svc.UnblockedBy(ctx, a.ID); len(unblocked) != 1 || unblocked[0].ID != b.ID {
		t.Errorf("completing a should unblock b, got %+v", unblocked)
	}
	if _, err := svc.RemoveDependencies(ctx, c.ID, []int64{b.ID}); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Get(ctx, c.ID); got.IsBlocked() {
		t.Error("c should be free after removing the dependency")
	}
}

func TestReadyOrderAndParents(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	mustCreate(t, svc, "low")
	parent := mustCreate(t, svc, "parent", func(i *CreateTaskInput) { i.Priority = 5 })
	children, _ := svc.Split(ctx, parent.ID, []ChildSpec{{Title: "first"}, {Title: "second"}})

	ready, err := svc.Ready(ctx, 10, ClaimOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, r := range ready {
		titles = append(titles, r.Title)
	}
	if got := strings.Join(titles, ","); got != "first,second,low" {
		t.Errorf("unexpected order: %s", got)
	}

	// Blocking the parent holds back its children.
	blocker := mustCreate(t, svc, "blocker")
	svc.AddDependencies(ctx, parent.ID, []int64{blocker.ID})
	ready, _ = svc.Ready(ctx, 10, ClaimOptions{})
	for _, r := range ready {
		if r.ID == children[0].ID {
			t.Error("child of a blocked parent should not be ready")
		}
	}
}

func TestEveryWayToFinishRespectsOpenChildren(t *testing.T) {
	svc, wf, ctx := agentFixture(t)
	parent := mustCreate(t, svc, "parent")
	if _, err := svc.Split(ctx, parent.ID, []ChildSpec{{Title: "child"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Update(ctx, parent.ID, UpdateTaskInput{Status: ptr(StatusDone)}); !errors.Is(err, ErrHasOpenChildren) {
		t.Errorf("update: %v", err)
	}
	if _, err := wf.Advance(ctx, parent.ID); err != nil { // todo → doing
		t.Fatal(err)
	}
	if _, err := wf.Advance(ctx, parent.ID); !errors.Is(err, ErrHasOpenChildren) {
		t.Errorf("advance: %v", err)
	}
	if got, _ := svc.Get(ctx, parent.ID); got.Status != StatusDoing {
		t.Errorf("parent should still be doing, got %s", got.Status)
	}
}

func TestPhaseFollowsStatus(t *testing.T) {
	svc, wf, ctx := agentFixture(t)
	task := mustCreate(t, svc, "feature", func(i *CreateTaskInput) { i.Type = TypeFeature })

	phase := func() string {
		t.Helper()
		got, err := svc.Get(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		wc, err := wf.GetContext(ctx, got)
		if err != nil {
			t.Fatal(err)
		}
		return wc.CurrentPhase
	}
	for _, step := range []struct {
		status TaskStatus
		want   string
	}{{StatusDoing, "research"}, {StatusDone, "done"}, {StatusTodo, "todo"}} {
		if _, err := svc.Update(ctx, task.ID, UpdateTaskInput{Status: ptr(step.status)}); err != nil {
			t.Fatal(err)
		}
		if got := phase(); got != step.want {
			t.Errorf("status %s: phase %q, want %q", step.status, got, step.want)
		}
	}

	// Rows written by an older release may contradict themselves.
	svc.db.Exec("UPDATE tasks SET status = 'done', phase = 'review' WHERE id = ?", task.ID)
	if got := phase(); got != "done" {
		t.Errorf("a finished task should read as done, got %q", got)
	}
}

func TestUnknownStatusAndTypeAreExplained(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "x")
	if _, err := svc.Update(ctx, task.ID, UpdateTaskInput{Status: ptr(TaskStatus("blocked"))}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("status: %v", err)
	}
	if _, err := svc.Create(ctx, CreateTaskInput{Title: "x", Type: "nonsense", Source: SourceMCP}); !errors.Is(err, ErrInvalidInput) || !strings.Contains(err.Error(), "feature") {
		t.Errorf("type: %v", err)
	}
}

func TestSplitCreatesAllOrNothing(t *testing.T) {
	testDB := db.NewTestProjectDB(t)
	svc, ctx := NewTaskService(testDB), context.Background()
	svc.SetTemplates(NewTemplateService(testDB))
	parent := mustCreate(t, svc, "parent")
	if err := NewConfigService(testDB).Set(ctx, "template_enforcement", string(EnforcementStrict)); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Split(ctx, parent.ID, []ChildSpec{{Title: "good"}, {Title: "bad", Description: "no sections"}}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
	if children, _ := svc.Children(ctx, parent.ID); len(children) != 0 {
		t.Errorf("a failed split left %d children", len(children))
	}
}

func TestSearchAcceptsAnyText(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	want := mustCreate(t, svc, "Fix auth-flow in api/v1 for the user's C++ client")
	mustCreate(t, svc, "unrelated")
	for _, q := range []string{"auth-flow", "api/v1", "C++", "user's", "auth*", "auth AND client", `say "hi`, "title:fix"} {
		found, err := svc.Search(ctx, q, 10)
		if err != nil {
			t.Errorf("%q: %v", q, err)
			continue
		}
		if q != `say "hi` && (len(found) != 1 || found[0].ID != want.ID) {
			t.Errorf("%q: got %+v", q, found)
		}
	}
	for _, q := range []string{"***", "-", `"`} {
		if _, err := svc.Search(ctx, q, 10); err != nil {
			t.Errorf("%q should find nothing, not fail: %v", q, err)
		}
	}
	svc.AddNote(ctx, want.ID, "a", "deployed in commit deadbeef")
	if found, err := svc.Search(ctx, "deadbeef", 10); err != nil || len(found) != 1 {
		t.Errorf("notes should be searched: %v %v", found, err)
	}
}

func TestFilteredListReportsFilteredTotal(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	mustCreate(t, svc, "a", func(i *CreateTaskInput) { i.Category = "be" })
	mustCreate(t, svc, "b")
	result, err := svc.ListWithCount(ctx, ListTasksFilter{Category: "be"})
	if err != nil || result.Total != 1 {
		t.Errorf("total %d, err %v", result.Total, err)
	}
}

func TestWorktreeUsesTheMainCheckout(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	main, wt := filepath.Join(base, "main"), filepath.Join(base, "wt")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", main, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	os.MkdirAll(filepath.Join(main, ".tasks"), 0o755)
	os.MkdirAll(filepath.Join(main, "sub"), 0o755)
	os.WriteFile(filepath.Join(main, ".tasks", "tasks.db"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(main, "sub", "file"), []byte("x"), 0o644)
	git("init", "-q")
	git("add", "-A") // the worst case: the database itself is tracked
	git("commit", "-qm", "init")
	git("worktree", "add", "-q", wt)

	svc := &ProjectService{}
	for _, dir := range []string{main, filepath.Join(main, "sub"), wt, filepath.Join(wt, "sub"), filepath.Join(wt, "not", "there")} {
		if got, err := svc.DetectProject(dir); err != nil || got != main {
			t.Errorf("%s resolved to %q, %v", dir, got, err)
		}
	}
	if _, err := svc.DetectProject(base); !errors.Is(err, ErrNoProject) {
		t.Errorf("outside a project: %v", err)
	}

	// Triggers test the code of the worktree the caller is in.
	t.Chdir(wt)
	if got := svc.workDirFor(main); got != wt {
		t.Errorf("triggers would run in %q", got)
	}
	t.Chdir(main)
	if got := svc.workDirFor(main); got != main {
		t.Errorf("triggers would run in %q", got)
	}

	// Without a database in the main checkout the worktree keeps its own, also
	// when a directory above the main checkout has one.
	os.RemoveAll(filepath.Join(main, ".tasks"))
	os.MkdirAll(filepath.Join(base, ".tasks"), 0o755)
	os.WriteFile(filepath.Join(base, ".tasks", "tasks.db"), nil, 0o644)
	if got, err := svc.DetectProject(wt); err != nil || got != wt {
		t.Errorf("worktree with its own database resolved to %q, %v", got, err)
	}
}

func TestDependencyCannotDeadlockAFamily(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	parent, other := mustCreate(t, svc, "parent"), mustCreate(t, svc, "other")
	children, err := svc.Split(ctx, parent.ID, []ChildSpec{{Title: "a"}, {Title: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	a, b := children[0].ID, children[1].ID
	add := func(id, dep int64) error { _, err := svc.AddDependencies(ctx, id, []int64{dep}); return err }

	if err := add(b, a); err != nil {
		t.Errorf("siblings may be ordered: %v", err)
	}
	if err := add(other.ID, parent.ID); err != nil {
		t.Fatal(err)
	}
	// other waits for parent, parent for its children.
	if err := add(a, other.ID); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("child waiting for a task that waits for its parent: %v", err)
	}
	if _, err := svc.RemoveDependencies(ctx, other.ID, []int64{parent.ID}); err != nil {
		t.Fatal(err)
	}

	// A blocked parent blocks its children, and other cannot wait for one of them.
	if err := add(parent.ID, other.ID); err != nil {
		t.Fatal(err)
	}
	if err := add(other.ID, a); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("other waiting for a child it blocks: %v", err)
	}
	if got, _ := svc.Get(ctx, a); !got.IsBlocked() {
		t.Error("child should show the parent's blocker")
	}
	if _, err := svc.Claim(ctx, a, ClaimOptions{Owner: "x"}); !errors.Is(err, ErrConflict) {
		t.Errorf("child of a blocked parent should not be claimable: %v", err)
	}
}

func TestStartingATaskClaimsIt(t *testing.T) {
	svc, wf, ctx := agentFixture(t)
	task := mustCreate(t, svc, "x")
	if res, err := wf.AdvanceAs(ctx, task.ID, "a"); err != nil || res.Task.ClaimedBy != "a" {
		t.Fatalf("advance: %+v %v", res.Task, err)
	}
	start := UpdateTaskInput{Status: ptr(StatusDoing), ClaimFor: "b"}
	if got, err := svc.Update(ctx, task.ID, start); err != nil || got.ClaimedBy != "a" {
		t.Errorf("an active claim stays: %+v %v", got, err)
	}

	// The update itself must not count as activity of the session that is gone.
	svc.db.Exec("DROP TRIGGER tasks_after_update")
	svc.db.Exec("UPDATE tasks SET updated_at = datetime('now', '-5 hours')")
	svc.db.Exec("UPDATE task_claims SET claimed_at = datetime('now', '-5 hours')")
	if got, err := svc.Update(ctx, task.ID, start); err != nil || got.ClaimedBy != "b" {
		t.Errorf("an expired claim moves on: %+v %v", got, err)
	}
	if _, err := svc.Complete(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if got, err := svc.Update(ctx, task.ID, start); err != nil || got.ClaimedBy != "b" {
		t.Errorf("reopening claims: %+v %v", got, err)
	}
}

func TestNoteCountsAsActivity(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "x")
	svc.db.Exec("DROP TRIGGER tasks_after_update")
	svc.db.Exec("UPDATE tasks SET updated_at = datetime('now', '-90 days')")
	if b, _ := svc.Brief(ctx, 1); b.Stale != 1 {
		t.Fatalf("expected a stale task, got %d", b.Stale)
	}
	if _, err := svc.AddNote(ctx, task.ID, "a", "progress"); err != nil {
		t.Fatal(err)
	}
	if b, _ := svc.Brief(ctx, 1); b.Stale != 0 {
		t.Error("a task with a fresh note is not stale")
	}
	if got, _ := svc.Get(ctx, task.ID); got.Version != 1 {
		t.Error("a note should not change the version of the text")
	}
}

func TestSectionEditEdgeCases(t *testing.T) {
	body := "## Design\n\n```bash\n## install\nmake\n```\n\n## Notes\n\nkeep\n"
	if got := ParseSections(body); strings.Join(got, ",") != "Design,Notes" {
		t.Errorf("sections: %v", got)
	}
	if got := UpsertSection(body, "Design", "new"); got != "## Design\n\nnew\n\n## Notes\n\nkeep\n" {
		t.Errorf("code block was cut: %q", got)
	}
	if got := UpsertSection(body, "Design", "## design\n\nuse X"); SectionContent(got, "Design") != "use X" {
		t.Errorf("repeated heading: %q", got)
	}
	if got := ParseSections("## A\n\n```\nnever closed\n\n## B\n"); strings.Join(got, ",") != "A,B" {
		t.Errorf("an unclosed fence hides sections: %v", got)
	}
	if got := ParseSections("## A\r\n\r\ntext\r\n## B\r\n"); strings.Join(got, ",") != "A,B" {
		t.Errorf("CRLF: %v", got)
	}

	svc, _, ctx := agentFixture(t)
	task := mustCreate(t, svc, "x", func(i *CreateTaskInput) { i.Description = body })
	if _, err := svc.Update(ctx, task.ID, UpdateTaskInput{Section: &SectionEdit{Heading: "Design"}}); !errors.Is(err, ErrInvalidInput) {
		t.Errorf("forgotten content must not clear the section: %v", err)
	}
}

func TestImportIsAllOrNothing(t *testing.T) {
	svc, _, ctx := agentFixture(t)
	tasks := []Task{{Title: "a", Type: TypeTask}, {Title: "b", Type: "spike"}, {Title: "c", Type: TypeBug}}
	if _, _, err := ImportTasks(ctx, svc, tasks, SourceCLI); err == nil || !strings.Contains(err.Error(), `"b"`) {
		t.Errorf("expected b to be named: %v", err)
	}
	if list, _ := svc.List(ctx, ListTasksFilter{}); len(list) != 0 {
		t.Errorf("%d tasks were imported anyway", len(list))
	}
	svc.customTypes = []string{"spike"}
	if created, _, err := ImportTasks(ctx, svc, tasks, SourceCLI); err != nil || created != 3 {
		t.Errorf("created %d, err %v", created, err)
	}
}

func TestTriggerReturnsAlthoughAChildProcessStays(t *testing.T) {
	_, wf, ctx := agentFixture(t)
	wf.workDir = t.TempDir()
	start := time.Now()
	entry := wf.executeShell(ctx, 1, "x", PhaseAction{Command: "echo out; sleep 30 &"})
	if took := time.Since(start); took > 15*time.Second || !entry.Success || !strings.Contains(entry.Output, "out") {
		t.Errorf("took %s: %+v", took, entry)
	}
}

func TestRegistryDirectoryIsNotAProject(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".tasks"), 0o755)
	os.WriteFile(filepath.Join(home, ".tasks", "registry.db"), nil, 0o644)
	os.MkdirAll(filepath.Join(home, "somewhere"), 0o755)
	if got, err := (&ProjectService{}).DetectProject(filepath.Join(home, "somewhere")); !errors.Is(err, ErrNoProject) {
		t.Errorf("tasks would be written to %q (%v)", got, err)
	}
}

func TestOverviewSurvivesADamagedProject(t *testing.T) {
	manager, err := db.NewManagerWithRegistryDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	svc := NewProjectService(manager)
	good, bad := t.TempDir(), t.TempDir()
	if _, err := svc.Init(good, "good"); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(bad, ".tasks"), 0o755)
	os.WriteFile(filepath.Join(bad, ".tasks", "tasks.db"), []byte(strings.Repeat("not a database ", 500)), 0o644)
	if _, err := manager.RegistryDB().Exec("INSERT INTO projects (slug, name, path) VALUES ('bad', 'bad', ?)", bad); err != nil {
		t.Fatal(err)
	}
	overview, err := svc.Overview(context.Background())
	if err != nil || len(overview) != 2 {
		t.Fatalf("%+v %v", overview, err)
	}
	for _, o := range overview {
		if (o.Error != "") != (o.Project.Slug == "bad") {
			t.Errorf("%s: error %q", o.Project.Slug, o.Error)
		}
	}
}
