package cli

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/tomas-chudjak/kleidi-task/internal/core"
	"github.com/tomas-chudjak/kleidi-task/internal/render"
)

var roadmapCmd = &cobra.Command{
	Use:   "roadmap",
	Short: "Show the roadmap: high-level goals and ideas",
	Long: `Roadmap items are goals or ideas shown above the task list. The tasks that
fulfil an item are its steps. An item is closed only by you, never by itself.

  klt roadmap add "Public launch"
  klt roadmap plan R90 "FEAT: landing page" "Write the announcement"
  klt roadmap link R90 12 13
  klt roadmap close R90`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		all, _ := cmd.Flags().GetBool("all")
		return withTasks(func(tasks *core.TaskService, _ string) error {
			items, err := tasks.Roadmap(cmd.Context(), all)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				fmt.Println(`The roadmap is empty. Add an idea with: klt roadmap add "<title>"`)
				return nil
			}
			render.RoadmapFull(os.Stdout, items)
			return nil
		})
	},
}

var roadmapAddCmd = &cobra.Command{
	Use:   "add <title>...",
	Short: "Add a goal or an idea",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		description, _ := cmd.Flags().GetString("description")
		priority, _ := cmd.Flags().GetInt64("priority")
		return withTasks(func(tasks *core.TaskService, _ string) error {
			item, err := tasks.AddRoadmapItem(cmd.Context(), core.CreateTaskInput{
				Title:       strings.Join(args, " "),
				Description: description,
				Priority:    priority,
				Source:      core.SourceCLI,
			})
			if err != nil {
				return err
			}
			fmt.Printf("Added R%d — %s\n", item.ID, item.Title)
			return nil
		})
	},
}

var roadmapPlanCmd = &cobra.Command{
	Use:   "plan <item> <step title>...",
	Short: "Create tasks as steps of an item",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		item, err := parseRoadmapID(args[0])
		if err != nil {
			return err
		}
		return withTasks(func(tasks *core.TaskService, _ string) error {
			steps := make([]core.CreateTaskInput, len(args)-1)
			for i, title := range args[1:] {
				taskType, title := core.DetectTypeFromTitle(title, core.TypeTask)
				steps[i] = core.CreateTaskInput{Title: title, Type: taskType, Source: core.SourceCLI}
			}
			created, err := tasks.PlanSteps(cmd.Context(), item, steps)
			if err != nil {
				return err
			}
			for _, t := range created {
				printTaskRow("Created", t)
			}
			return nil
		})
	},
}

var roadmapLinkCmd = &cobra.Command{
	Use:   "link <item> <task-id>...",
	Short: "Make existing tasks steps of an item",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		item, err := parseRoadmapID(args[0])
		if err != nil {
			return err
		}
		ids, err := parseIDs(args[1:])
		if err != nil {
			return err
		}
		return withTasks(func(tasks *core.TaskService, _ string) error {
			if _, err := tasks.LinkSteps(cmd.Context(), item, ids); err != nil {
				return err
			}
			fmt.Printf("Linked %s to R%d\n", core.FormatIDs(ids), item)
			return nil
		})
	},
}

var roadmapUnlinkCmd = &cobra.Command{
	Use:   "unlink <task-id>...",
	Short: "Detach tasks from their item",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ids, err := parseIDs(args)
		if err != nil {
			return err
		}
		return withTasks(func(tasks *core.TaskService, _ string) error {
			if err := tasks.UnlinkSteps(cmd.Context(), ids); err != nil {
				return err
			}
			fmt.Printf("Unlinked %s\n", core.FormatIDs(ids))
			return nil
		})
	},
}

var roadmapCloseCmd = &cobra.Command{
	Use:   "close <item>",
	Short: "Close an item; asks for confirmation at the terminal",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := parseRoadmapID(args[0])
		if err != nil {
			return err
		}
		return withTasks(func(tasks *core.TaskService, _ string) error {
			item, err := tasks.Get(cmd.Context(), id)
			if err != nil {
				return err
			}
			// Agents run klt from a shell as well, so there is no flag to skip the
			// question and a piped answer does not count.
			if info, err := os.Stdin.Stat(); err != nil || info.Mode()&os.ModeCharDevice == 0 {
				return core.ErrUserCloses
			}
			fmt.Printf("Close R%d %q (%s)? [y/N] ", id, item.Title, render.RoadmapState(item))
			answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
				fmt.Println("Left open.")
				return nil
			}
			if _, err := tasks.CloseRoadmapItem(cmd.Context(), id); err != nil {
				return err
			}
			fmt.Printf("Closed R%d — %s\n", id, item.Title)
			return nil
		})
	},
}

// parseRoadmapID accepts R90 as shown in the roadmap, and the plain task ID.
func parseRoadmapID(arg string) (int64, error) {
	ids, err := parseIDs([]string{strings.TrimLeft(arg, "Rr")})
	if err != nil {
		return 0, fmt.Errorf("invalid roadmap item: %s", arg)
	}
	return ids[0], nil
}

func init() {
	roadmapCmd.Flags().Bool("all", false, "Include closed items")
	roadmapAddCmd.Flags().StringP("description", "d", "", "Description")
	roadmapAddCmd.Flags().Int64P("priority", "p", 0, "Priority (higher = more important)")
	roadmapCmd.AddCommand(roadmapAddCmd, roadmapPlanCmd, roadmapLinkCmd, roadmapUnlinkCmd, roadmapCloseCmd)
	rootCmd.AddCommand(roadmapCmd)
}
