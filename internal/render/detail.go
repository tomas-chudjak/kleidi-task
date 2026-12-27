package render

import (
	"fmt"
	"strings"
	"time"

	"github.com/tomas-chudjak/kleidi-task/internal/core"
)

// notesShown limits how much of a long work log comes with a task. The latest
// entries say where the work stands.
const notesShown = 20

const timeFormat = "2006-01-02 15:04"

// Detail renders one task with everything a session needs to continue it.
func Detail(d core.TaskDetail) string {
	t := d.Task
	var b strings.Builder

	fmt.Fprintf(&b, "# #%d %s\n\n", t.ID, t.Title)
	facts := []string{string(t.Type), string(t.Status)}
	if t.Priority > 0 {
		facts = append(facts, fmt.Sprintf("priority %d", t.Priority))
	}
	if t.Category != "" {
		facts = append(facts, "category "+t.Category)
	}
	if t.IsArchived {
		facts = append(facts, "archived")
	}
	facts = append(facts, fmt.Sprintf("version %d", t.Version))
	fmt.Fprintf(&b, "%s\n", strings.Join(facts, " · "))

	dates := fmt.Sprintf("created %s · updated %s", t.CreatedAt.Format(timeFormat), t.UpdatedAt.Format(timeFormat))
	if t.CompletedAt != nil {
		dates += " · completed " + t.CompletedAt.Format(timeFormat)
	}
	fmt.Fprintf(&b, "%s\n", dates)
	if t.Metadata != nil {
		if t.Metadata.ConversationID != "" {
			fmt.Fprintf(&b, "conversation %s\n", t.Metadata.ConversationID)
		}
		if t.Metadata.SessionID != "" {
			fmt.Fprintf(&b, "session %s\n", t.Metadata.SessionID)
		}
	}
	if t.ClaimedBy != "" && t.ClaimedAt != nil {
		fmt.Fprintf(&b, "claimed by %s at %s\n", t.ClaimedBy, t.ClaimedAt.Format(timeFormat))
	}
	if t.IsBlocked() {
		fmt.Fprintf(&b, "BLOCKED by %s — do not start before they are done\n", core.FormatIDs(t.BlockedBy))
	}

	if t.IsRoadmap() {
		fmt.Fprintf(&b, "roadmap item R%d: %s — only the user closes it\n", t.ID, RoadmapState(t))
	}
	if t.RoadmapID != 0 {
		fmt.Fprintf(&b, "step %d of roadmap item R%d\n", t.ChildOrder, t.RoadmapID)
	} else if t.ParentID != nil {
		fmt.Fprintf(&b, "part of #%d (step %d)\n", *t.ParentID, t.ChildOrder)
	}
	writeTasks(&b, "Waits for", d.DependsOn)
	writeTasks(&b, "Blocks", d.Blocks)
	writeTasks(&b, "Child tasks", d.Children)

	if t.Description != "" {
		fmt.Fprintf(&b, "\n--- Description ---\n\n%s\n", strings.TrimSpace(t.Description))
	}

	if n := len(d.Notes); n > 0 {
		notes := d.Notes
		fmt.Fprintf(&b, "\n--- Notes (%d) ---\n", n)
		if n > notesShown {
			fmt.Fprintf(&b, "\n_%d older notes omitted — see them with `klt show %d`_\n", n-notesShown, t.ID)
			notes = notes[n-notesShown:]
		}
		for _, note := range notes {
			fmt.Fprintf(&b, "\n[%s · %s]\n%s\n", note.CreatedAt.Format(timeFormat), orEmpty(note.Author), note.Body)
		}
	}

	if d.Workflow != nil {
		fmt.Fprintf(&b, "\n--- Workflow ---\n\n%s", Workflow(*d.Workflow))
	}
	return strings.TrimRight(b.String(), "\n")
}

// Workflow renders the current phase and what it asks for.
func Workflow(wc core.WorkflowContext) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Workflow: %s (phase %d/%d)\n", wc.CurrentPhase, wc.PhaseIndex+1, len(wc.Phases))
	if wc.CurrentPrompt != "" {
		fmt.Fprintf(&b, "Phase instruction: %s\n", wc.CurrentPrompt)
	}
	if wc.CurrentOutput != "" {
		fmt.Fprintf(&b, "Phase output: record this phase's outcome in the %q section via task_update (section=%q). task_advance is blocked until that section has content.\n", "## "+wc.CurrentOutput, wc.CurrentOutput)
	}
	if wc.NextPhase != "" {
		fmt.Fprintf(&b, "Next phase: %s\n", wc.NextPhase)
	}
	return b.String()
}

// RemainingPhases renders the phases after the current one, with what each asks for.
func RemainingPhases(wc core.WorkflowContext) string {
	if len(wc.Remaining) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nPhases after this one:\n")
	for _, step := range wc.Remaining {
		fmt.Fprintf(&b, "- %s", step.Phase)
		if step.Prompt != "" {
			fmt.Fprintf(&b, ": %s", step.Prompt)
		}
		if step.Output != "" {
			fmt.Fprintf(&b, " Record the outcome in the %q section.", "## "+step.Output)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func writeTasks(b *strings.Builder, label string, tasks []core.Task) {
	if len(tasks) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n", label)
	for _, t := range tasks {
		fmt.Fprintf(b, "- #%d [%s] %s\n", t.ID, t.Status, t.Title)
	}
}

// Overview renders the unfinished work of all projects as a markdown table.
func Overview(projects []core.ProjectOverview) string {
	var b strings.Builder
	var missing, failed []string
	b.WriteString("| project | todo | doing | blocked | stale | next |\n|---|---|---|---|---|---|\n")
	for _, p := range projects {
		if p.Missing {
			missing = append(missing, p.Project.Slug)
			continue
		}
		if p.Error != "" {
			failed = append(failed, fmt.Sprintf("%s: %s", p.Project.Slug, p.Error))
			continue
		}
		next := EmptyCell
		if p.Next != nil {
			next = fmt.Sprintf("#%d %s", p.Next.ID, p.Next.Title)
		}
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d | %s |\n", escapeMarkdownCell(p.Project.Slug), p.Todo, p.Doing, p.Blocked, p.Stale, escapeMarkdownCell(next))
	}
	fmt.Fprintf(&b, "\nStale: open and unchanged for %d days.", int(core.StaleAfter.Hours()/24))
	for _, f := range failed {
		fmt.Fprintf(&b, "\nCould not read %s", f)
	}
	if len(missing) > 0 {
		fmt.Fprintf(&b, "\nNo database found, skipped: %s. Remove them with `klt project prune`.", strings.Join(missing, ", "))
	}
	return b.String()
}

// Brief renders the digest a new session starts with. It is empty when the
// project has no open work.
func Brief(project string, brief core.Brief) string {
	if brief.Todo == 0 && len(brief.Doing) == 0 {
		return ""
	}
	const shown = 5
	var b strings.Builder
	fmt.Fprintf(&b, "kleidi-task · %s: %d todo, %d in progress, %d blocked\n", project, brief.Todo, len(brief.Doing), len(brief.Blocked))

	if len(brief.Doing) > 0 {
		b.WriteString("In progress:\n")
		for i, t := range brief.Doing {
			if i == shown {
				fmt.Fprintf(&b, "- … and %d more\n", len(brief.Doing)-shown)
				break
			}
			line := fmt.Sprintf("- #%d %s", t.ID, Title(t))
			if t.ClaimedBy != "" {
				line += " — " + t.ClaimedBy
			}
			if idle := time.Since(t.UpdatedAt); idle > 24*time.Hour {
				line += fmt.Sprintf(", untouched for %d days", int(idle.Hours()/24))
			}
			b.WriteString(line + "\n")
		}
	}
	if len(brief.Ready) > 0 {
		b.WriteString("Ready next:\n")
		for _, t := range brief.Ready {
			fmt.Fprintf(&b, "- #%d %s\n", t.ID, Title(t))
		}
	}
	if brief.Stale > 0 {
		fmt.Fprintf(&b, "%d open task(s) unchanged for over %d days.\n", brief.Stale, int(core.StaleAfter.Hours()/24))
	}
	b.WriteString("Read a task with task_get, log progress with task_note.")
	return b.String()
}
