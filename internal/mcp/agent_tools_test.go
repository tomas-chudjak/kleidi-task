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
		"task_advance", "task_claim", "task_complete", "task_create", "task_delete", "task_depend",
		"task_get", "task_history", "task_list", "task_next", "task_note", "task_review",
		"task_search", "task_split", "task_update", "template_get",
	}
	if !slices.Equal(got, want) {
		t.Errorf("tools:\n got %v\nwant %v", got, want)
	}
}
