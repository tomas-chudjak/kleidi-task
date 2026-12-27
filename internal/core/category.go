package core

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/tomas-chudjak/kleidi-task/internal/db/generated"
)

// CategoryService handles category business logic.
type CategoryService struct {
	queries *generated.Queries
}

// NewCategoryService creates a new CategoryService.
func NewCategoryService(db *sql.DB) *CategoryService {
	return &CategoryService{queries: generated.New(db)}
}

// List returns all categories for the project.
func (s *CategoryService) List(ctx context.Context) ([]Category, error) {
	rows, err := s.queries.ListCategories(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing categories: %w", err)
	}

	categories := make([]Category, len(rows))
	for i, row := range rows {
		categories[i] = Category{
			ID:    row.ID,
			Name:  row.Name,
			Color: row.Color,
		}
	}
	return categories, nil
}

// Usage returns every category tasks use, most used first, followed by those
// that are only registered. Tasks take any text as a category, so the registered
// ones alone say little about a project.
func (s *CategoryService) Usage(ctx context.Context) ([]CategoryUsage, error) {
	rows, err := s.queries.ListCategoryUsage(ctx)
	if err != nil {
		return nil, fmt.Errorf("counting tasks by category: %w", err)
	}
	registered, err := s.List(ctx)
	if err != nil {
		return nil, err
	}

	usage := make([]CategoryUsage, 0, len(rows)+len(registered))
	used := make(map[string]bool, len(rows))
	for _, r := range rows {
		usage = append(usage, CategoryUsage{Name: r.Name, Tasks: r.Tasks})
		used[r.Name] = true
	}
	for _, c := range registered {
		if !used[c.Name] {
			usage = append(usage, CategoryUsage{Name: c.Name})
		}
	}
	return usage, nil
}

// Create adds a new category.
func (s *CategoryService) Create(ctx context.Context, name, color string) (Category, error) {
	if name == "" {
		return Category{}, fmt.Errorf("%w: category name is required", ErrInvalidInput)
	}
	if color == "" {
		color = "#8a8dab"
	}

	row, err := s.queries.CreateCategory(ctx, generated.CreateCategoryParams{
		Name:  name,
		Color: color,
	})
	if err != nil {
		return Category{}, fmt.Errorf("creating category: %w", err)
	}

	return Category{ID: row.ID, Name: row.Name, Color: row.Color}, nil
}

// Get returns a single category by ID.
func (s *CategoryService) Get(ctx context.Context, id int64) (Category, error) {
	row, err := s.queries.GetCategory(ctx, id)
	if err != nil {
		return Category{}, fmt.Errorf("getting category: %w", err)
	}
	return Category{ID: row.ID, Name: row.Name, Color: row.Color}, nil
}

// Update modifies an existing category.
func (s *CategoryService) Update(ctx context.Context, id int64, name, color string) (Category, error) {
	if name == "" {
		return Category{}, fmt.Errorf("%w: category name is required", ErrInvalidInput)
	}
	if color == "" {
		color = "#8a8dab"
	}

	row, err := s.queries.UpdateCategory(ctx, generated.UpdateCategoryParams{
		Name:  name,
		Color: color,
		ID:    id,
	})
	if err != nil {
		return Category{}, fmt.Errorf("updating category: %w", err)
	}
	return Category{ID: row.ID, Name: row.Name, Color: row.Color}, nil
}

// DeleteByID removes a category by ID.
func (s *CategoryService) DeleteByID(ctx context.Context, id int64) error {
	if err := s.queries.DeleteCategoryByID(ctx, id); err != nil {
		return fmt.Errorf("deleting category: %w", err)
	}
	return nil
}

// Delete removes a category by name.
func (s *CategoryService) Delete(ctx context.Context, name string) error {
	if err := s.queries.DeleteCategory(ctx, name); err != nil {
		return fmt.Errorf("deleting category: %w", err)
	}
	return nil
}
