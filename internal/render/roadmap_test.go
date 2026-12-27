package render

import (
	"strings"
	"testing"

	"github.com/tomas-chudjak/kleidi-task/internal/core"
)

func TestRoadmapAboveTheTable(t *testing.T) {
	item := core.Task{ID: 90, Type: core.TypeRoadmap, Title: "Public\nlaunch", Status: core.StatusTodo, ChildTotal: 5, ChildDone: 3}
	idea := core.Task{ID: 91, Type: core.TypeRoadmap, Title: "Teams", Status: core.StatusTodo}
	step := core.Task{ID: 1, Type: core.TypeTask, Title: "Page", Status: core.StatusTodo, RoadmapID: 90, ParentID: &item.ID}
	got := Markdown([]core.Task{step}, ListMeta{Project: "p", Roadmap: []core.Task{item, idea}})
	want := "**p**\n\n**Roadmap**\n\n- R90 Public launch — ███░░ 3/5\n- R91 Teams — idea\n\n| # |"
	if !strings.HasPrefix(got, want) {
		t.Errorf("got:\n%s", got)
	}
	if !strings.Contains(got, "| Page [R90] |") {
		t.Errorf("the step should name its item:\n%s", got)
	}

	if got := Markdown(nil, ListMeta{Project: "p"}); strings.Contains(got, "Roadmap") {
		t.Errorf("no items, no block:\n%s", got)
	}

	item.ChildDone = 5
	if got := RoadmapState(item); got != "█████ 5/5 ready to close" {
		t.Error(got)
	}
	many := make([]core.Task, RoadmapShown+2)
	if got := RoadmapMarkdown(many); strings.Count(got, "\n- R") != RoadmapShown || !strings.Contains(got, "2 more") {
		t.Errorf("the block should be capped:\n%s", got)
	}
}
