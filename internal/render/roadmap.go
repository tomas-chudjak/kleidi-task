package render

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/tomas-chudjak/kleidi-task/internal/core"
)

// RoadmapShown limits the roadmap above a task list. The list is read into the
// context of every session, so a long backlog of ideas must not grow it.
const RoadmapShown = 5

const barWidth = 5

// RoadmapState renders where a roadmap item stands: an idea without steps, its
// progress, or that it waits for the user to close it.
func RoadmapState(t core.Task) string {
	switch {
	case t.Status == core.StatusDone:
		return "closed"
	case t.ChildTotal == 0:
		return "idea"
	}
	full := int(t.ChildDone * barWidth / t.ChildTotal)
	state := fmt.Sprintf("%s%s %d/%d", strings.Repeat("█", full), strings.Repeat("░", barWidth-full), t.ChildDone, t.ChildTotal)
	if t.ReadyToClose() {
		state += " ready to close"
	}
	return state
}

// RoadmapMarkdown renders the block above a markdown task list.
func RoadmapMarkdown(items []core.Task) string {
	var b strings.Builder
	b.WriteString("**Roadmap**\n")
	shown, more := capRoadmap(items)
	for _, t := range shown {
		fmt.Fprintf(&b, "\n- R%d %s — %s", t.ID, oneLine(t.Title), RoadmapState(t))
	}
	if more > 0 {
		fmt.Fprintf(&b, "\n- … %d more: `klt roadmap`", more)
	}
	return b.String()
}

// RoadmapTable renders the block above a terminal task list.
func RoadmapTable(w io.Writer, items []core.Task) {
	shown, more := capRoadmap(items)
	RoadmapFull(w, shown)
	if more > 0 {
		fmt.Fprintf(w, "  … %d more: klt roadmap\n", more)
	}
}

// RoadmapFull renders every given item for the terminal.
func RoadmapFull(w io.Writer, items []core.Task) {
	fmt.Fprintln(w, "ROADMAP")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, t := range items {
		fmt.Fprintf(tw, "  R%d\t%s\t%s\n", t.ID, oneLine(t.Title), RoadmapState(t))
	}
	tw.Flush()
}

func capRoadmap(items []core.Task) (shown []core.Task, more int) {
	if len(items) <= RoadmapShown {
		return items, 0
	}
	return items[:RoadmapShown], len(items) - RoadmapShown
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
