package core

import "time"

// Source represents the entry point that created or modified a task.
type Source string

const (
	SourceCLI Source = "cli"
	SourceMCP Source = "mcp"
	SourceUI  Source = "ui"
	SourceAPI Source = "api"
)

// TaskType differentiates between tasks, bugs, features, and hotfixes.
type TaskType string

const (
	TypeTask    TaskType = "task"
	TypeBug     TaskType = "bug"
	TypeFeature TaskType = "feature"
	TypeHotfix  TaskType = "hotfix"
)

// ValidTaskTypes contains all valid task types.
var ValidTaskTypes = []TaskType{TypeTask, TypeBug, TypeFeature, TypeHotfix}

// TaskStatus represents the lifecycle state of a task.
type TaskStatus string

const (
	StatusTodo  TaskStatus = "todo"
	StatusDoing TaskStatus = "doing"
	StatusDone  TaskStatus = "done"
)

// TaskMetadata holds optional structured data stored in the metadata JSON column.
type TaskMetadata struct {
	ConversationID string `json:"conversation_id,omitempty"`
	SessionID      string `json:"session_id,omitempty"`
}

// Task is the domain representation of a task or bug.
type Task struct {
	ID          int64         `json:"id"`
	Type        TaskType      `json:"type"`
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"`
	Status      TaskStatus    `json:"status"`
	Priority    int64         `json:"priority"`
	Category    string        `json:"category,omitempty"`
	Phase       string        `json:"phase,omitempty"`
	IsArchived  bool          `json:"is_archived"`
	Metadata    *TaskMetadata `json:"metadata,omitempty"`
	Source      Source        `json:"source"`
	CreatedAt   time.Time     `json:"created_at"`
	UpdatedAt   time.Time     `json:"updated_at"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
	CreatedBy   int64         `json:"created_by"`
	AssignedTo  *int64        `json:"assigned_to,omitempty"`

	// ParentID links a child task to the parent it was split out of.
	ParentID *int64 `json:"parent_id,omitempty"`
	// RoadmapID is set when that parent is a roadmap item. Populated by the list
	// and get paths.
	RoadmapID int64 `json:"roadmap_id,omitempty"`
	// ChildOrder is the position among siblings — the order the work lands in.
	ChildOrder int64 `json:"child_order,omitempty"`
	// ChildTotal and ChildDone report a parent's progress. Both are zero for a
	// task that has no children; populated by the list and get paths.
	ChildTotal int64 `json:"child_total,omitempty"`
	ChildDone  int64 `json:"child_done,omitempty"`

	// BlockedBy lists the unfinished tasks this one depends on. Blocked is
	// derived, not a status: it clears itself when the last of them is done.
	BlockedBy []int64 `json:"blocked_by,omitempty"`
	// ClaimedBy names the session working on the task, while it is doing.
	ClaimedBy string     `json:"claimed_by,omitempty"`
	ClaimedAt *time.Time `json:"claimed_at,omitempty"`
	// Version counts title and description changes, starting at 1. Pass it back
	// as UpdateTaskInput.ExpectedVersion to avoid overwriting a newer text.
	// Populated when a single task is read, zero in lists.
	Version int64 `json:"version,omitempty"`
}

// IsParent reports whether the task has been split into children.
func (t Task) IsParent() bool { return t.ChildTotal > 0 }

// IsBlocked reports whether an unfinished dependency holds the task back.
func (t Task) IsBlocked() bool { return len(t.BlockedBy) > 0 && t.Status != StatusDone }

// IsChild reports whether the task belongs to a parent.
func (t Task) IsChild() bool { return t.ParentID != nil }

// ChildSpec describes one child task to create when splitting a parent.
type ChildSpec struct {
	Title string `json:"title"`
	// Description is optional. When empty the child inherits the type's
	// template skeleton — the parent carries the spec, a child is a slice of it.
	Description string `json:"description,omitempty"`
}

// CreateTaskInput holds the parameters for creating a new task.
type CreateTaskInput struct {
	Title          string   `json:"title"`
	Description    string   `json:"description,omitempty"`
	Type           TaskType `json:"type"`
	Priority       int64    `json:"priority"`
	Category       string   `json:"category,omitempty"`
	ConversationID string   `json:"conversation_id,omitempty"`
	SessionID      string   `json:"session_id,omitempty"`
	// RoadmapID makes the new task a step of that roadmap item.
	RoadmapID int64  `json:"roadmap_id,omitempty"`
	Source    Source `json:"source"` // required, set by entry point
}

// UpdateTaskInput holds the parameters for updating a task.
// Nil fields are not updated.
type UpdateTaskInput struct {
	Title       *string     `json:"title,omitempty"`
	Description *string     `json:"description,omitempty"`
	Status      *TaskStatus `json:"status,omitempty"`
	Type        *TaskType   `json:"type,omitempty"`
	Priority    *int64      `json:"priority,omitempty"`
	Category    *string     `json:"category,omitempty"`

	// RoadmapID makes the task a step of that roadmap item; 0 detaches it.
	RoadmapID *int64 `json:"roadmap_id,omitempty"`

	// Section replaces one "## " section and leaves the rest of the stored
	// description alone. Cannot be combined with Description.
	Section *SectionEdit `json:"section,omitempty"`
	// ClaimFor claims the task for this session when Status moves it to doing.
	// A claim that is refused does not stop the update.
	ClaimFor string `json:"-"`
	// Source is who makes the change. Agents have to leave the outcome of the
	// work behind before they can set a task to done.
	Source Source `json:"-"`
	// ExpectedVersion rejects the update when the text changed since it was read.
	ExpectedVersion *int64 `json:"expected_version,omitempty"`
}

// CategoryUsage is a category and the number of tasks in it.
type CategoryUsage struct {
	Name  string `json:"name"`
	Tasks int64  `json:"tasks"`
}

// SectionEdit is the new content of one description section.
type SectionEdit struct {
	Heading string  `json:"heading"`
	Content *string `json:"content"`
}

// Note is one entry of a task's append-only work log.
type Note struct {
	ID        int64     `json:"id"`
	TaskID    int64     `json:"task_id"`
	Author    string    `json:"author,omitempty"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
}

// Revision is a title and description that a later change replaced.
type Revision struct {
	// Version is the Task.Version this text belonged to.
	Version     int64     `json:"version"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	ReplacedAt  time.Time `json:"replaced_at"`
}

// DeletedTask is a task that can still be restored.
type DeletedTask struct {
	ID        int64      `json:"id"`
	Type      TaskType   `json:"type"`
	Title     string     `json:"title"`
	Status    TaskStatus `json:"status"`
	DeletedAt time.Time  `json:"deleted_at"`
}

// TaskDetail is a task with everything a session needs to continue the work.
type TaskDetail struct {
	Task Task `json:"task"`
	// DependsOn lists all dependencies, finished ones included.
	DependsOn []Task           `json:"depends_on,omitempty"`
	Blocks    []Task           `json:"blocks,omitempty"`
	Children  []Task           `json:"children,omitempty"`
	Notes     []Note           `json:"notes,omitempty"`
	Workflow  *WorkflowContext `json:"workflow,omitempty"`
}

// ListTasksFilter holds filter parameters for listing tasks.
// Status and Type support comma-separated multi-select (e.g. "todo,doing").
type ListTasksFilter struct {
	Status        string  `json:"status,omitempty"`   // comma-separated: "todo", "todo,doing"
	Type          string  `json:"type,omitempty"`     // comma-separated: "bug", "bug,feature"
	Category      string  `json:"category,omitempty"` // comma-separated: "backend", "backend,frontend"
	MinPriority   *int64  `json:"min_priority,omitempty"`
	CreatedAfter  *string `json:"created_after,omitempty"`  // ISO 8601 datetime
	CreatedBefore *string `json:"created_before,omitempty"` // ISO 8601 datetime
	Limit         int64   `json:"limit"`
	Offset        int64   `json:"offset"`
}

// ListResult holds paginated task results.
type ListResult struct {
	Tasks      []Task `json:"tasks"`
	Total      int64  `json:"total"`
	Limit      int64  `json:"limit"`
	Offset     int64  `json:"offset"`
	TotalPages int64  `json:"total_pages"`
	Page       int64  `json:"page"`
}

// Category represents a custom label/area of work for tasks.
type Category struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// Commit represents a git commit linked to a task.
type Commit struct {
	Hash      string    `json:"hash"`
	ShortHash string    `json:"short_hash"`
	Message   string    `json:"message"`
	Author    string    `json:"author"`
	Date      time.Time `json:"date"`
}

// TypeCount holds a count per task type.
type TypeCount struct {
	Type  TaskType `json:"type"`
	Count int64    `json:"count"`
}

// ExtendedStats holds detailed statistics for a project.
type ExtendedStats struct {
	ProjectStats
	CompletedThisWeek int64       `json:"completed_this_week"`
	TypeBreakdown     []TypeCount `json:"type_breakdown"`
	RecentCompleted   []Task      `json:"recent_completed"`
	Total             int64       `json:"total"`
}

// Project represents a registered project in the global registry.
type Project struct {
	ID               int64     `json:"id"`
	Slug             string    `json:"slug"`
	Name             string    `json:"name"`
	Path             string    `json:"path"`
	LastSeenAt       time.Time `json:"last_seen_at"`
	CreatedAt        time.Time `json:"created_at"`
	CachedTodoCount  int64     `json:"cached_todo_count"`
	CachedDoingCount int64     `json:"cached_doing_count"`
	CachedTotalCount int64     `json:"cached_total_count"`
}

// ProjectStats holds aggregate statistics for a project.
type ProjectStats struct {
	Todo     int64 `json:"todo"`
	Doing    int64 `json:"doing"`
	Done     int64 `json:"done"`
	BugsOpen int64 `json:"bugs_open"`
}

// SuggestionKind classifies the source pattern of a suggestion.
type SuggestionKind string

const (
	SuggestTodo  SuggestionKind = "todo"
	SuggestFixme SuggestionKind = "fixme"
	SuggestHack  SuggestionKind = "hack"
	SuggestXXX   SuggestionKind = "xxx"
)

// Suggestion represents a task suggestion derived from source code analysis.
type Suggestion struct {
	Kind           SuggestionKind `json:"kind"`
	Text           string         `json:"text"`
	File           string         `json:"file"`
	Line           int            `json:"line"`
	ExistingTaskID *int64         `json:"existing_task_id,omitempty"`
}
