package api

import (
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/tomas-chudjak/kleidi-task/internal/api/handlers"
	"github.com/tomas-chudjak/kleidi-task/internal/api/middleware"
	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/ui"
)

// Access describes who can reach the server.
type Access struct {
	// Network is set when the server listens on more than this machine.
	Network bool
	// AllowedHosts are the names it answers to besides this machine. A server on
	// the network answers to any name unless some are given.
	AllowedHosts []string
}

// Exposed reports whether anyone but this machine may be calling, either
// directly or through a reverse proxy that serves one of the allowed names.
func (a Access) Exposed() bool {
	return a.Network || slices.ContainsFunc(a.AllowedHosts, func(h string) bool { return !middleware.IsLoopback(h) })
}

// NewRouter creates a chi router with all REST API and UI routes.
func NewRouter(projectService *core.ProjectService, access Access) http.Handler {
	r := chi.NewRouter()

	r.Use(middleware.Logger)
	if !access.Network || len(access.AllowedHosts) > 0 {
		r.Use(middleware.AllowedHosts(access.AllowedHosts))
	}
	r.Use(http.NewCrossOriginProtection().Handler)
	r.Use(middleware.RequestID)
	r.Use(middleware.BasicAuth(projectService.UserService()))

	taskHandler := handlers.NewTaskHandler(projectService)
	projectHandler := handlers.NewProjectHandler(projectService)
	systemHandler := handlers.NewSystemHandler()

	// UI routes (dashboard, project pages, static assets)
	ui.MountRoutes(r, projectService, middleware.TrustedCaller(access.Exposed()))

	r.Route("/api/v1", func(r chi.Router) {
		// System
		r.Get("/health", systemHandler.Health)
		r.Get("/version", systemHandler.Version)

		// Projects
		r.Get("/projects", projectHandler.List)
		r.Get("/projects/{slug}", projectHandler.Get)
		r.Get("/projects/{slug}/tasks", taskHandler.ListByProject)
		r.Get("/projects/{slug}/stats", projectHandler.Stats)

		// Tasks
		r.Post("/projects/{slug}/tasks", taskHandler.Create)
		r.Get("/projects/{slug}/tasks/{id}", taskHandler.Get)
		r.Patch("/projects/{slug}/tasks/{id}", taskHandler.Update)
		r.Delete("/projects/{slug}/tasks/{id}", taskHandler.Delete)
		r.Post("/projects/{slug}/tasks/{id}/complete", taskHandler.Complete)
		r.Post("/projects/{slug}/tasks/{id}/split", taskHandler.Split)
		r.Get("/projects/{slug}/tasks/{id}/children", taskHandler.Children)
		r.Get("/projects/{slug}/next", taskHandler.Ready)
		r.Post("/projects/{slug}/tasks/{id}/claim", taskHandler.Claim)
		r.Get("/projects/{slug}/tasks/{id}/notes", taskHandler.Notes)
		r.Post("/projects/{slug}/tasks/{id}/notes", taskHandler.AddNote)
		r.Post("/projects/{slug}/tasks/{id}/dependencies", taskHandler.AddDependencies)
		r.Delete("/projects/{slug}/tasks/{id}/dependencies/{depID}", taskHandler.RemoveDependency)
		r.Post("/projects/{slug}/tasks/{id}/archive", taskHandler.Archive)
		r.Post("/projects/{slug}/tasks/{id}/unarchive", taskHandler.Unarchive)
	})

	return r
}

// NewServer creates an http.Server with the given handler and address.
func NewServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:         addr,
		Handler:      handler,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}
}
