package cli

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/db"
	"github.com/tomas-chudjak/kleidi-task/internal/render"
)

// withProjects runs fn with the project registry open.
func withProjects(fn func(*core.ProjectService) error) error {
	manager, err := db.NewManager()
	if err != nil {
		return fmt.Errorf("initializing database: %w", err)
	}
	defer manager.Close()
	return fn(core.NewProjectService(manager))
}

// withTasks runs fn with the task service of the project in the current directory.
func withTasks(fn func(tasks *core.TaskService, projectName string) error) error {
	return withProjects(func(projects *core.ProjectService) error {
		cwd, err := os.Getwd()
		if err != nil {
			return fmt.Errorf("getting current directory: %w", err)
		}
		path, err := projects.DetectProject(cwd)
		if err != nil {
			return err
		}
		tasks, err := projects.TaskServiceFor(path)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		if p, err := projects.GetByPath(path); err == nil {
			name = p.Name
		}
		return fn(tasks, name)
	})
}

func parseIDs(args []string) ([]int64, error) {
	ids := make([]int64, len(args))
	for i, a := range args {
		id, err := strconv.ParseInt(strings.TrimPrefix(a, "#"), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid task ID: %s", a)
		}
		ids[i] = id
	}
	return ids, nil
}

// cliUser names the person at the terminal in notes and claims.
func cliUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		return "cli-" + u.Username
	}
	return "cli"
}

var noteCmd = &cobra.Command{
	Use:   "note <id> <text>...",
	Short: "Append a note to a task's work log",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := parseIDs(args[:1])
		if err != nil {
			return err
		}
		return withTasks(func(tasks *core.TaskService, _ string) error {
			if _, err := tasks.AddNote(cmd.Context(), ids[0], cliUser(), strings.Join(args[1:], " ")); err != nil {
				return err
			}
			fmt.Printf("Added a note to #%d\n", ids[0])
			return nil
		})
	},
}

var claimCmd = &cobra.Command{
	Use:   "claim <id>",
	Short: "Take a task and move it to doing",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := parseIDs(args)
		if err != nil {
			return err
		}
		force, _ := cmd.Flags().GetBool("force")
		return withTasks(func(tasks *core.TaskService, _ string) error {
			task, err := tasks.Claim(cmd.Context(), ids[0], core.ClaimOptions{Owner: cliUser(), Force: force})
			if err != nil {
				return err
			}
			printTaskRow("Claimed", task)
			return nil
		})
	},
}

var nextCmd = &cobra.Command{
	Use:   "next",
	Short: "Show the tasks that can be started now, best first",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		claim, _ := cmd.Flags().GetBool("claim")
		limit, _ := cmd.Flags().GetInt64("limit")
		opts := core.ClaimOptions{Owner: cliUser()}
		opts.Type, _ = cmd.Flags().GetString("type")
		opts.Category, _ = cmd.Flags().GetString("category")
		return withTasks(func(tasks *core.TaskService, _ string) error {
			if claim {
				task, ok, err := tasks.ClaimNext(cmd.Context(), opts)
				if err != nil {
					return err
				}
				if ok {
					printTaskRow("Claimed", task)
					return nil
				}
			} else {
				ready, err := tasks.Ready(cmd.Context(), limit, opts)
				if err != nil {
					return err
				}
				if len(ready) > 0 {
					printTaskTable(ready)
					return nil
				}
			}
			fmt.Println("No task is ready.")
			return nil
		})
	},
}

var blockCmd = &cobra.Command{
	Use:   "block <id> <depends-on-id>...",
	Short: "Make a task wait until other tasks are done",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := parseIDs(args)
		if err != nil {
			return err
		}
		remove, _ := cmd.Flags().GetBool("remove")
		return withTasks(func(tasks *core.TaskService, _ string) error {
			change := tasks.AddDependencies
			if remove {
				change = tasks.RemoveDependencies
			}
			task, err := change(cmd.Context(), ids[0], ids[1:])
			if err != nil {
				return err
			}
			if task.IsBlocked() {
				fmt.Printf("#%d is blocked by %s\n", task.ID, core.FormatIDs(task.BlockedBy))
			} else {
				fmt.Printf("#%d is not blocked\n", task.ID)
			}
			return nil
		})
	},
}

var revisionsCmd = &cobra.Command{
	Use:   "revisions <id>",
	Short: "Show earlier texts of a task, or put one back",
	Long: `Every change of a title or description keeps the text it replaced.

  klt revisions 42               list the versions
  klt revisions 42 --show 3      print version 3
  klt revisions 42 --restore 3   make version 3 the current text again`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := parseIDs(args)
		if err != nil {
			return err
		}
		show, _ := cmd.Flags().GetInt64("show")
		restore, _ := cmd.Flags().GetInt64("restore")
		return withTasks(func(tasks *core.TaskService, _ string) error {
			if restore != 0 {
				task, err := tasks.Revert(cmd.Context(), ids[0], restore)
				if err != nil {
					return err
				}
				fmt.Printf("#%d has the text of version %d again (now version %d)\n", task.ID, restore, task.Version)
				return nil
			}
			task, err := tasks.Get(cmd.Context(), ids[0])
			if err != nil {
				return err
			}
			revisions, err := tasks.Revisions(cmd.Context(), ids[0])
			if err != nil {
				return err
			}
			for _, r := range revisions {
				if show == r.Version {
					fmt.Printf("%s\n\n%s\n", r.Title, r.Description)
					return nil
				}
				if show == 0 {
					fmt.Printf("%3d  until %s  %6d chars  %s\n", r.Version, r.ReplacedAt.Format("2006-01-02 15:04"), len(r.Description), r.Title)
				}
			}
			if show != 0 {
				return fmt.Errorf("version %d of task #%d: %w", show, ids[0], core.ErrNotFound)
			}
			fmt.Printf("%3d  current                %6d chars  %s\n", task.Version, len(task.Description), task.Title)
			return nil
		})
	},
}

var restoreCmd = &cobra.Command{
	Use:   "restore [id]",
	Short: "Bring back a deleted task, or list the deleted ones",
	Args:  cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := parseIDs(args)
		if err != nil {
			return err
		}
		return withTasks(func(tasks *core.TaskService, _ string) error {
			if len(ids) == 1 {
				task, err := tasks.Restore(cmd.Context(), ids[0])
				if err != nil {
					return err
				}
				printTaskRow("Restored", task)
				return nil
			}
			deleted, err := tasks.Deleted(cmd.Context())
			if err != nil {
				return err
			}
			if len(deleted) == 0 {
				fmt.Println("No deleted tasks.")
			}
			for _, t := range deleted {
				fmt.Printf("#%d  %s  %s (%s)\n", t.ID, t.DeletedAt.Format("2006-01-02 15:04"), t.Title, t.Type)
			}
			return nil
		})
	},
}

var briefCmd = &cobra.Command{
	Use:   "brief",
	Short: "Print a short digest of open work, for the start of a session",
	Long: `Prints what is in progress and what is ready next. Outside a project, or with
nothing open, it prints nothing and succeeds, so it is safe as a session start hook.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		err := withTasks(func(tasks *core.TaskService, name string) error {
			brief, err := tasks.Brief(cmd.Context(), 3)
			if err != nil {
				return err
			}
			if text := render.Brief(name, brief); text != "" {
				fmt.Println(text)
			}
			return nil
		})
		if errors.Is(err, core.ErrNoProject) {
			return nil
		}
		return err
	},
}

var overviewCmd = &cobra.Command{
	Use:   "overview",
	Short: "Show unfinished work across all projects",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return withProjects(func(projects *core.ProjectService) error {
			overview, err := projects.Overview(cmd.Context())
			if err != nil {
				return err
			}
			fmt.Println(render.Overview(overview))
			return nil
		})
	},
}

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check the stored data and backups of all projects",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		return withProjects(func(projects *core.ProjectService) error {
			health, err := projects.Doctor(cmd.Context())
			if err != nil {
				return err
			}
			for _, h := range health {
				backup := "no backup"
				if h.Backup != "" {
					backup = "backup " + h.BackupAt.Format("2006-01-02 15:04")
				}
				mark := "ok     "
				if len(h.Problems) > 0 {
					mark = "PROBLEM"
				}
				fmt.Printf("%s  %s  (%s)\n", mark, h.Project.Slug, backup)
				for _, p := range h.Problems {
					fmt.Printf("         - %s\n", p)
				}
			}
			return nil
		})
	},
}

var projectPruneCmd = &cobra.Command{
	Use:   "prune",
	Short: "Forget registered projects whose database no longer exists",
	Long:  "Lists the projects that would be removed from the registry. Pass --yes to remove them. No file is deleted.",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		yes, _ := cmd.Flags().GetBool("yes")
		return withProjects(func(projects *core.ProjectService) error {
			gone, err := projects.Prune(!yes)
			if err != nil {
				return err
			}
			for _, p := range gone {
				fmt.Printf("%s  %s\n", p.Slug, p.Path)
			}
			switch {
			case len(gone) == 0:
				fmt.Println("Nothing to prune.")
			case yes:
				fmt.Printf("Removed %d project(s) from the registry.\n", len(gone))
			default:
				fmt.Println("Run again with --yes to remove these from the registry.")
			}
			return nil
		})
	},
}

func init() {
	claimCmd.Flags().Bool("force", false, "Take the task even if it is blocked or someone else holds it")
	nextCmd.Flags().Bool("claim", false, "Claim the first one")
	nextCmd.Flags().Int64("limit", 5, "Maximum number of tasks to show")
	nextCmd.Flags().String("type", "", "Only these types (comma-separated)")
	nextCmd.Flags().String("category", "", "Only these categories (comma-separated)")
	blockCmd.Flags().Bool("remove", false, "Remove the dependencies instead")
	revisionsCmd.Flags().Int64("show", 0, "Print this version")
	revisionsCmd.Flags().Int64("restore", 0, "Make this version the current text")
	projectPruneCmd.Flags().Bool("yes", false, "Remove the listed projects from the registry")

	projectCmd.AddCommand(projectPruneCmd)
	rootCmd.AddCommand(noteCmd, claimCmd, nextCmd, blockCmd, revisionsCmd, restoreCmd, briefCmd, overviewCmd, doctorCmd)
}
