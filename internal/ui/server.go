package ui

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/go-chi/chi/v5"
)

//go:embed static
var staticFS embed.FS

// MountRoutes adds UI routes to the given chi router. trusted guards the routes
// that configure commands to run on this machine.
func MountRoutes(r chi.Router, projectService *core.ProjectService, trusted func(http.Handler) http.Handler) {
	h := &UIHandler{projectService: projectService}

	// Static assets
	staticSub, _ := fs.Sub(staticFS, "static")
	fileServer := http.FileServer(http.FS(staticSub))
	r.Handle("/static/*", http.StripPrefix("/static/", fileServer))

	// Pages
	r.Get("/", h.Dashboard)
	r.Get("/p/{slug}", h.Project)
	r.Get("/p/{slug}/board", h.Board)
	r.Get("/p/{slug}/settings", h.Settings)
	r.Get("/p/{slug}/archive", h.ArchivePage)
	r.Get("/p/{slug}/t/new", h.TaskNewPage)
	r.Post("/p/{slug}/tasks/new", h.CreateDetailedTask)
	r.Get("/p/{slug}/t/{id}", h.TaskDetail)

	// HTMX fragment endpoints (accept JSON, return HTML)
	r.Get("/p/{slug}/search", h.SearchTasks)
	r.Post("/p/{slug}/tasks", h.CreateTask)
	r.Post("/p/{slug}/tasks/{id}/complete", h.CompleteTask)
	r.Post("/p/{slug}/tasks/{id}/move", h.MoveTask)
	r.Post("/p/{slug}/tasks/bulk", h.BulkAction)
	r.Delete("/p/{slug}/tasks/{id}", h.DeleteTask)
	r.Patch("/p/{slug}/tasks/{id}/field", h.UpdateTaskField)
	r.Post("/p/{slug}/tasks/{id}/delete", h.DeleteTaskRedirect)
	r.Post("/p/{slug}/tasks/{id}/advance", h.AdvanceTask)
	r.Get("/p/{slug}/tasks/{id}/history", h.TaskHistory)
	r.Post("/p/{slug}/tasks/{id}/archive", h.ArchiveTaskRedirect)
	r.Post("/p/{slug}/tasks/{id}/unarchive", h.UnarchiveTaskRedirect)

	// Export
	r.Get("/p/{slug}/export", h.ExportTasks)

	// Project configuration
	r.Post("/p/{slug}/settings/config", h.SaveConfig)

	// Hooks
	r.With(trusted).Post("/p/{slug}/hooks", h.CreateHook)
	r.Delete("/p/{slug}/hooks/{hookID}", h.DeleteHook)

	// Workflows
	r.Get("/p/{slug}/workflows", h.WorkflowsPage)
	r.Post("/p/{slug}/workflows", h.CreateCustomType)
	r.Get("/p/{slug}/workflows/{taskType}", h.WorkflowEditor)
	r.Patch("/p/{slug}/workflows/{taskType}", h.UpdateWorkflow)
	r.Delete("/p/{slug}/workflows/{taskType}", h.DeleteCustomType)

	// Template management
	r.Get("/p/{slug}/templates/{tplID}", h.TemplateDetail)
	r.Post("/p/{slug}/templates", h.CreateTemplate)
	r.Patch("/p/{slug}/templates/{tplID}", h.UpdateTemplate)
	r.Delete("/p/{slug}/templates/{tplID}", h.DeleteTemplate)
	r.Post("/p/{slug}/templates/{tplID}/delete", h.DeleteTemplateRedirect)

	// Category management
	r.Get("/p/{slug}/categories", h.ListCategories)
	r.Post("/p/{slug}/categories", h.CreateCategory)
	r.Patch("/p/{slug}/categories/{catID}", h.UpdateCategory)
	r.Delete("/p/{slug}/categories/{catID}", h.DeleteCategory)
}
