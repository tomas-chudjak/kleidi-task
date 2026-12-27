package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func caller(t *testing.T, session *mcp.ClientSession, slug string) func(tool string, args map[string]any) (string, bool) {
	return func(tool string, args map[string]any) (string, bool) {
		t.Helper()
		args["project"] = slug
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		if res.StructuredContent != nil {
			t.Errorf("%s returned structured content, which makes clients drop the text", tool)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
}

func TestMCPAgentSeesInstructionsAndRelations(t *testing.T) {
	session, slug, cleanup := setupTestServer(t)
	defer cleanup()
	call := caller(t, session, slug)

	call("task_create", map[string]any{"title": "FEAT: first", "priority": 5})
	call("task_create", map[string]any{"title": "second"})
	call("task_depend", map[string]any{"id": 2, "add": []int{1}})

	list, _ := call("task_list", map[string]any{})
	if !strings.Contains(list, "second [blocked by #1]") {
		t.Errorf("list should show the blocker: %s", list)
	}

	text, _ := call("task_next", map[string]any{"claim": true})
	for _, want := range []string{"Claimed for this session", "# #1 first", "claimed by test-client-", "Blocks:\n- #2", "Phase instruction:", `section="Design"`} {
		if !strings.Contains(text, want) {
			t.Errorf("task_next misses %q:\n%s", want, text)
		}
	}
	if text, isErr := call("task_claim", map[string]any{"id": 2}); !isErr || !strings.Contains(text, "blocked by #1") {
		t.Errorf("blocked claim: %s", text)
	}

	call("task_update", map[string]any{"id": 1, "section": "Design", "section_content": "use X"})
	call("task_note", map[string]any{"id": 1, "note": "halfway there"})
	if text, _ := call("task_advance", map[string]any{"id": 1}); !strings.Contains(text, "Phase instruction:") {
		t.Errorf("advancing should hand over the next instruction: %s", text)
	}
	if text, _ := call("task_get", map[string]any{"id": 1}); !strings.Contains(text, "halfway there") || !strings.Contains(text, "use X") {
		t.Errorf("task_get: %s", text)
	}
	if text, isErr := call("task_update", map[string]any{"id": 1, "description": "x", "expected_version": 1}); !isErr {
		t.Errorf("outdated version should be rejected: %s", text)
	}
	if text, _ := call("task_complete", map[string]any{"id": 1}); !strings.Contains(text, "Now unblocked:\n- #2 second") {
		t.Errorf("task_complete: %s", text)
	}
}

func TestMCPTemplateRulesReachTheAgent(t *testing.T) {
	session, slug, cleanup := setupTestServer(t)
	defer cleanup()
	text, _ := caller(t, session, slug)("template_get", map[string]any{"type": "bug"})
	if !strings.Contains(text, "Rules for filling this template") {
		t.Errorf("rules are missing: %s", text)
	}
}

func TestMCPListStaysSmall(t *testing.T) {
	session, slug, cleanup := setupTestServer(t)
	defer cleanup()
	call := caller(t, session, slug)
	for i := 0; i < 50; i++ {
		call("task_create", map[string]any{"title": "task", "description": strings.Repeat("long ", 500)})
	}
	if text, _ := call("task_list", map[string]any{}); len(text) > 5000 {
		t.Errorf("a page of 50 tasks costs %d bytes", len(text))
	}
}

// Every session pays for the definitions of all tools, so adding one is a
// decision and not a side effect.
func TestMCPToolSet(t *testing.T) {
	session, _, cleanup := setupTestServer(t)
	defer cleanup()
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
	}
	slices.Sort(got)
	want := []string{
		"category_create", "category_list",
		"project_backup", "project_current", "project_list", "project_overview", "project_stats",
		"roadmap_add",
		"task_advance", "task_claim", "task_complete", "task_create", "task_delete", "task_depend",
		"task_get", "task_history", "task_list", "task_next", "task_note", "task_review",
		"task_search", "task_split", "task_update", "template_get",
	}
	if !slices.Equal(got, want) {
		t.Errorf("tools:\n got %v\nwant %v", got, want)
	}
}

func TestMCPClaimShowsTheWholeWorkflow(t *testing.T) {
	session, slug, cleanup := setupTestServer(t)
	defer cleanup()
	call := caller(t, session, slug)
	call("task_create", map[string]any{"title": "BUG: broken"})
	call("task_create", map[string]any{"title": "BUG: broken too"})
	for tool, args := range map[string]map[string]any{"task_claim": {"id": 1}, "task_next": {"claim": true}} {
		if text, _ := call(tool, args); !strings.Contains(text, "Phases after this one:\n- fixing") || !strings.Contains(text, "- verifying") {
			t.Errorf("%s should list the phases ahead:\n%s", tool, text)
		}
	}
	if text, _ := call("task_get", map[string]any{"id": 1}); strings.Contains(text, "Phases after this one") {
		t.Error("task_get should stay short")
	}
}

func TestMCPFinishNamesWhatIsMissing(t *testing.T) {
	session, slug, cleanup := setupTestServer(t)
	defer cleanup()
	call := caller(t, session, slug)
	for range 2 {
		call("task_create", map[string]any{"title": "BUG: broken"})
	}
	for tool, args := range map[string]map[string]any{"task_complete": {"id": 1}, "task_update": {"id": 2, "status": "done"}} {
		if text, isErr := call(tool, args); isErr || !strings.Contains(text, "## Root cause") || !strings.Contains(text, "a note") {
			t.Errorf("%s: %s", tool, text)
		}
	}
	call("task_create", map[string]any{"title": "plain"})
	if text, _ := call("task_complete", map[string]any{"id": 3, "note": "did it"}); strings.Contains(text, "missing") {
		t.Errorf("nothing is missing: %s", text)
	}
	if text, _ := call("task_get", map[string]any{"id": 3}); !strings.Contains(text, "did it") {
		t.Errorf("the note should be stored: %s", text)
	}
}

func TestMCPNewCategoryNamesTheExistingOnes(t *testing.T) {
	session, slug, cleanup := setupTestServer(t)
	defer cleanup()
	call := caller(t, session, slug)
	create := func(category string) string {
		text, _ := call("task_create", map[string]any{"title": "x", "category": category})
		return text
	}
	if text := create("backend"); strings.Contains(text, "Note:") {
		t.Errorf("the first category needs no hint: %s", text)
	}
	if text := create("backend"); strings.Contains(text, "Note:") {
		t.Errorf("a known category needs no hint: %s", text)
	}
	if text := create("server"); !strings.Contains(text, "Existing: backend (2)") {
		t.Errorf("create: %s", text)
	}
	if text, _ := call("task_update", map[string]any{"id": 1, "category": "api"}); !strings.Contains(text, "backend (2), server (1)") {
		t.Errorf("update: %s", text)
	}
	if text, _ := call("category_list", map[string]any{}); !strings.Contains(text, "server (1)") {
		t.Errorf("category_list: %s", text)
	}
}

func TestMCPRoadmap(t *testing.T) {
	session, slug, cleanup := setupTestServer(t)
	defer cleanup()
	call := caller(t, session, slug)

	if text, isErr := call("roadmap_add", map[string]any{"title": "Launch"}); isErr || !strings.Contains(text, "Added R1") {
		t.Fatalf("roadmap_add: %s", text)
	}
	if text, _ := call("task_create", map[string]any{"title": "page", "roadmap": 1}); !strings.Contains(text, "step 1 of roadmap item R1") {
		t.Errorf("task_create: %s", text)
	}
	call("task_create", map[string]any{"title": "news"})
	call("task_update", map[string]any{"id": 3, "roadmap": 1})
	if text, _ := call("task_list", map[string]any{"status": "doing"}); !strings.Contains(text, "- R1 Launch — ░░░░░ 0/2") {
		t.Errorf("the roadmap is above every list, also a filtered one: %s", text)
	}

	call("task_complete", map[string]any{"id": 2, "note": "n"})
	if text, _ := call("task_complete", map[string]any{"id": 3, "note": "n"}); !strings.Contains(text, "Tell the user") {
		t.Errorf("the last step should ask for the user: %s", text)
	}
	for tool, args := range map[string]map[string]any{
		"task_complete": {"id": 1, "note": "n"},
		"task_update":   {"id": 1, "status": "done"},
		"task_advance":  {"id": 1},
		"task_delete":   {"id": 1},
		"task_claim":    {"id": 1, "force": true},
	} {
		if text, isErr := call(tool, args); !isErr {
			t.Errorf("%s on a roadmap item: %s", tool, text)
		}
	}
	if text, _ := call("task_get", map[string]any{"id": 1}); !strings.Contains(text, "only the user closes it") || strings.Contains(text, "Next phase") {
		t.Errorf("task_get: %s", text)
	}
}
