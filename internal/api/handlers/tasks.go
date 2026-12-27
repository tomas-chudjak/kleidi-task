package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/tomas-chudjak/kleidi-task/internal/core"
)

type TaskHandler struct {
	projectService *core.ProjectService
}

func NewTaskHandler(ps *core.ProjectService) *TaskHandler {
	return &TaskHandler{projectService: ps}
}

func (h *TaskHandler) taskServiceForSlug(slug string) (*core.TaskService, error) {
	project, err := h.projectService.GetBySlug(slug)
	if err != nil {
		return nil, err
	}
	return h.projectService.TaskServiceFor(project.Path)
}

func (h *TaskHandler) parseID(r *http.Request) (int64, error) {
	idStr := chi.URLParam(r, "id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%w: invalid task ID: %s", core.ErrInvalidInput, idStr)
	}
	return id, nil
}

// ListByProject returns tasks for a project with optional filters.
func (h *TaskHandler) ListByProject(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	filter := core.ListTasksFilter{Limit: 50}

	if s := r.URL.Query().Get("status"); s != "" {
		filter.Status = s
	}
	if t := r.URL.Query().Get("type"); t != "" {
		filter.Type = t
	}
	if l := r.URL.Query().Get("limit"); l != "" {
		if limit, err := strconv.ParseInt(l, 10, 64); err == nil {
			filter.Limit = limit
		}
	}
	if o := r.URL.Query().Get("offset"); o != "" {
		if offset, err := strconv.ParseInt(o, 10, 64); err == nil {
			filter.Offset = offset
		}
	}
	if p := r.URL.Query().Get("min_priority"); p != "" {
		if pri, err := strconv.ParseInt(p, 10, 64); err == nil {
			filter.MinPriority = &pri
		}
	}
	if v := r.URL.Query().Get("created_after"); v != "" {
		filter.CreatedAfter = &v
	}
	if v := r.URL.Query().Get("created_before"); v != "" {
		filter.CreatedBefore = &v
	}

	result, err := svc.ListWithCount(r.Context(), filter)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, result)
}

// Create adds a new task to a project.
func (h *TaskHandler) Create(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	var input struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		Type        string `json:"type"`
		Priority    int64  `json:"priority"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, fmt.Errorf("%w: invalid JSON body", core.ErrInvalidInput))
		return
	}

	taskType := core.TaskType(input.Type)
	title := input.Title
	if input.Type == "" {
		taskType, title = core.DetectTypeFromTitle(title, core.TypeTask)
	}

	task, err := svc.Create(r.Context(), core.CreateTaskInput{
		Title:       title,
		Description: input.Description,
		Type:        taskType,
		Priority:    input.Priority,
		Source:      core.SourceAPI,
	})
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusCreated, task)
}

// Get returns a single task.
func (h *TaskHandler) Get(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	task, err := svc.Get(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, task)
}

// Update partially updates a task.
func (h *TaskHandler) Update(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	var input struct {
		Title       *string `json:"title"`
		Description *string `json:"description"`
		Status      *string `json:"status"`
		Type        *string `json:"type"`
		Priority    *int64  `json:"priority"`
		Category    *string `json:"category"`

		Section         *core.SectionEdit `json:"section"`
		ExpectedVersion *int64            `json:"expected_version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, fmt.Errorf("%w: invalid JSON body", core.ErrInvalidInput))
		return
	}

	updateInput := core.UpdateTaskInput{
		Category:        input.Category,
		Section:         input.Section,
		ExpectedVersion: input.ExpectedVersion,
	}
	if input.Title != nil {
		updateInput.Title = input.Title
	}
	if input.Description != nil {
		updateInput.Description = input.Description
	}
	if input.Status != nil {
		s := core.TaskStatus(*input.Status)
		updateInput.Status = &s
	}
	if input.Type != nil {
		t := core.TaskType(*input.Type)
		updateInput.Type = &t
	}
	if input.Priority != nil {
		updateInput.Priority = input.Priority
	}

	task, err := svc.Update(r.Context(), id, updateInput)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, task)
}

// Delete permanently removes a task.
func (h *TaskHandler) Delete(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	if err := svc.Delete(r.Context(), id); err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, map[string]bool{"success": true})
}

// Archive marks a completed task as archived.
func (h *TaskHandler) Archive(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	task, err := svc.Archive(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, task)
}

// Unarchive restores an archived task back to done.
func (h *TaskHandler) Unarchive(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	task, err := svc.Unarchive(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, task)
}

// Complete marks a task as done.
func (h *TaskHandler) Complete(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	// The body is optional: a plain POST completes the task.
	var input struct {
		Note   string `json:"note"`
		Author string `json:"author"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil && !errors.Is(err, io.EOF) {
		respondError(w, fmt.Errorf("%w: invalid JSON body", core.ErrInvalidInput))
		return
	}

	task, err := svc.CompleteWith(r.Context(), id, core.CompleteOptions{Note: input.Note, Author: input.Author, Source: core.SourceAPI})
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, task)
}

// Split breaks a task into ordered child tasks.
func (h *TaskHandler) Split(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	var input struct {
		Children []core.ChildSpec `json:"children"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		respondError(w, fmt.Errorf("%w: %v", core.ErrInvalidInput, err))
		return
	}

	children, err := svc.Split(r.Context(), id, input.Children)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusCreated, children)
}

// Children lists a task's child tasks in order.
func (h *TaskHandler) Children(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	svc, err := h.taskServiceForSlug(slug)
	if err != nil {
		respondError(w, err)
		return
	}

	id, err := h.parseID(r)
	if err != nil {
		respondError(w, err)
		return
	}

	children, err := svc.Children(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}

	respondJSON(w, http.StatusOK, children)
}

// taskRequest resolves the service and task ID from the URL. On failure it has
// already written the response and returns ok=false.
func (h *TaskHandler) taskRequest(w http.ResponseWriter, r *http.Request) (svc *core.TaskService, id int64, ok bool) {
	svc, err := h.taskServiceForSlug(chi.URLParam(r, "slug"))
	if err == nil {
		id, err = h.parseID(r)
	}
	if err != nil {
		respondError(w, err)
		return nil, 0, false
	}
	return svc, id, true
}

func decodeBody(w http.ResponseWriter, r *http.Request, into any) bool {
	if err := json.NewDecoder(r.Body).Decode(into); err != nil {
		respondError(w, fmt.Errorf("%w: %v", core.ErrInvalidInput, err))
		return false
	}
	return true
}

// Ready lists the tasks that can be started now, best first.
func (h *TaskHandler) Ready(w http.ResponseWriter, r *http.Request) {
	svc, err := h.taskServiceForSlug(chi.URLParam(r, "slug"))
	if err != nil {
		respondError(w, err)
		return
	}
	q := r.URL.Query()
	tasks, err := svc.Ready(r.Context(), 10, core.ClaimOptions{Type: q.Get("type"), Category: q.Get("category")})
	if err != nil {
		respondError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, tasks)
}

// Claim assigns a task to a session and moves it to doing.
func (h *TaskHandler) Claim(w http.ResponseWriter, r *http.Request) {
	svc, id, ok := h.taskRequest(w, r)
	if !ok {
		return
	}
	var input struct {
		Owner string `json:"owner"`
		Force bool   `json:"force"`
	}
	if !decodeBody(w, r, &input) {
		return
	}
	task, err := svc.Claim(r.Context(), id, core.ClaimOptions{Owner: input.Owner, Force: input.Force})
	if err != nil {
		respondError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, task)
}

// Notes lists a task's work log, oldest first.
func (h *TaskHandler) Notes(w http.ResponseWriter, r *http.Request) {
	svc, id, ok := h.taskRequest(w, r)
	if !ok {
		return
	}
	notes, err := svc.Notes(r.Context(), id)
	if err != nil {
		respondError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, notes)
}

// AddNote appends an entry to a task's work log.
func (h *TaskHandler) AddNote(w http.ResponseWriter, r *http.Request) {
	svc, id, ok := h.taskRequest(w, r)
	if !ok {
		return
	}
	var input struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	}
	if !decodeBody(w, r, &input) {
		return
	}
	if u, ok := core.UserFromContext(r.Context()); ok {
		input.Author = u.Username
	}
	note, err := svc.AddNote(r.Context(), id, input.Author, input.Body)
	if err != nil {
		respondError(w, err)
		return
	}
	respondJSON(w, http.StatusCreated, note)
}

// AddDependencies makes a task wait for others.
func (h *TaskHandler) AddDependencies(w http.ResponseWriter, r *http.Request) {
	svc, id, ok := h.taskRequest(w, r)
	if !ok {
		return
	}
	var input struct {
		DependsOn []int64 `json:"depends_on"`
	}
	if !decodeBody(w, r, &input) {
		return
	}
	task, err := svc.AddDependencies(r.Context(), id, input.DependsOn)
	if err != nil {
		respondError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, task)
}

// RemoveDependency removes one dependency from a task.
func (h *TaskHandler) RemoveDependency(w http.ResponseWriter, r *http.Request) {
	svc, id, ok := h.taskRequest(w, r)
	if !ok {
		return
	}
	dep, err := strconv.ParseInt(chi.URLParam(r, "depID"), 10, 64)
	if err != nil {
		respondError(w, fmt.Errorf("%w: invalid dependency ID", core.ErrInvalidInput))
		return
	}
	task, err := svc.RemoveDependencies(r.Context(), id, []int64{dep})
	if err != nil {
		respondError(w, err)
		return
	}
	respondJSON(w, http.StatusOK, task)
}
