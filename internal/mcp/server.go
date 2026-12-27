package mcp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"

	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/db"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// serverInstructions is sent to the client on initialize. It exists to keep
// the way agents use the tracker stable across sessions and clients.
const serverInstructions = `kleidi-task is a local task tracker: the durable memory of a project's work,
shared by every session and agent.

Working on a task:
1. task_next finds what to do, or task_get reads a given task. Read its notes
   and phase instruction before starting.
2. task_claim (or task_next with claim=true) takes the task for this session.
3. task_note logs progress, decisions and commits. The description is the spec:
   change one part of it with task_update section + section_content.
4. task_advance moves through the workflow phases. task_complete finishes and
   takes a note on what was done.
   Leave a note on what is left before stopping with the work unfinished.
Use task_depend when one task has to wait for another.

The roadmap above the task list holds high-level goals and ideas (R<id>). Record
an idea with roadmap_add; its steps are ordinary tasks created with the roadmap
parameter. Only the user closes an item: never do it for them, not in a shell either.

Output contract — task_list and task_search return a pre-rendered markdown
table, task_list with the roadmap above it. Print that block verbatim. Do not rebuild it as bullets, do not add or
drop columns, do not re-sort rows, and do not summarize it in prose instead of
showing it. Rows are already ordered by priority DESC, then created_at DESC.
Add your own commentary after the table, never in place of it.`

// Server wraps the MCP server with kleidi-task services.
type Server struct {
	mcpServer      *mcp.Server
	manager        *db.Manager
	projectService *core.ProjectService
	// sessionTag tells this process apart from other sessions of the same client.
	sessionTag string
}

// NewServer creates a new MCP server with all tools registered.
func NewServer(version string) (*Server, error) {
	manager, err := db.NewManager()
	if err != nil {
		return nil, fmt.Errorf("initializing database: %w", err)
	}

	projectService := core.NewProjectService(manager)

	mcpServer := mcp.NewServer(&mcp.Implementation{
		Name:    "kleidi-task",
		Title:   "Kleidi Task — local task tracker",
		Version: version,
	}, &mcp.ServerOptions{Instructions: serverInstructions})

	s := &Server{
		mcpServer:      mcpServer,
		manager:        manager,
		projectService: projectService,
		sessionTag:     newSessionTag(),
	}

	s.registerTools()

	return s, nil
}

// newSessionTag returns a short random tag. One client session has its own
// server process, so the tag lives exactly as long as the session.
func newSessionTag() string {
	b := make([]byte, 3)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// sessionName identifies the calling session in claims and notes, for example
// "claude-code-3fa2b1".
func (s *Server) sessionName(req *mcp.CallToolRequest) string {
	name := "agent"
	if req != nil && req.Session != nil {
		if p := req.Session.InitializeParams(); p != nil && p.ClientInfo != nil && p.ClientInfo.Name != "" {
			name = p.ClientInfo.Name
		}
	}
	return name + "-" + s.sessionTag
}

// readOnly marks tools that change nothing, so a client can run them without asking.
var readOnly = &mcp.ToolAnnotations{ReadOnlyHint: true}

// addTool registers a tool whose result is its text only. The handlers also
// return a typed value, but sending it as structured content made clients such
// as Claude Code show that JSON and drop the text — and the text is where the
// rendered table and the workflow instructions are.
func addTool[In, Out any](s *Server, tool *mcp.Tool, handler mcp.ToolHandlerFor[In, Out]) {
	mcp.AddTool(s.mcpServer, tool, func(ctx context.Context, req *mcp.CallToolRequest, input In) (*mcp.CallToolResult, any, error) {
		result, _, err := handler(ctx, req, input)
		return result, nil, err
	})
}

// RunStdio starts the MCP server on stdio transport.
func (s *Server) RunStdio(ctx context.Context) error {
	defer s.manager.Close()
	return s.mcpServer.Run(ctx, &mcp.StdioTransport{})
}
