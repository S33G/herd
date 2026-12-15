package display_test

import (
	"reflect"
	"testing"

	"herd/internal/display"
)

func TestShortPath(t *testing.T) {
	cases := []struct {
		raw, home, want string
	}{
		{"", "/Users/cj", ""},
		{"  /Users/cj/code/gantry  ", "/Users/cj", "~/code/gantry"},
		{"/Users/cj", "/Users/cj", "~"},
		{"/Users/cj/", "/Users/cj/", "~"},
		{"/Users/cj2/code/gantry", "/Users/cj", "/Users/cj2/code/gantry"},
		{"/code/scraper", "/Users/cj", "/code/scraper"},
		{"gantry-ops", "/Users/cj", "gantry-ops"},
		{"/Users/cj/code/gantry", "", "/Users/cj/code/gantry"},
	}
	for _, tc := range cases {
		if got := display.ShortPath(tc.raw, tc.home); got != tc.want {
			t.Errorf("ShortPath(%q, %q) = %q, want %q", tc.raw, tc.home, got, tc.want)
		}
	}
}

func TestProjectName(t *testing.T) {
	cases := []struct {
		raw, want string
	}{
		{"", ""},
		{"   ", ""},
		{"/Users/cj/code/gantry/", "gantry"},
		{"~/code/price-tracker", "price-tracker"},
		{"git@example.com:org/gantry-ops.git", "gantry-ops"},
		{"https://github.com/org/herd.git", "herd"},
		{"gantry-ops", "gantry-ops"},
	}
	for _, tc := range cases {
		if got := display.ProjectName(tc.raw); got != tc.want {
			t.Errorf("ProjectName(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestFitPath(t *testing.T) {
	cases := []struct {
		path string
		maxW int
		want string
	}{
		{"~/code/gantry", 20, "~/code/gantry"},
		{"~/code/gantry", 13, "~/code/gantry"},
		{"~/work/org/team/gantry", 15, "…/team/gantry"},
		{"~/work/org/team/gantry", 10, "…/gantry"},
		{"~/very-long-repository-name", 10, "…tory-name"},
		{"~/code/café-app", 10, "…/café-app"},
		{"~/code/gantry", 0, ""},
		{"~/code/gantry", 1, "…"},
		{"", 10, ""},
	}
	for _, tc := range cases {
		if got := display.FitPath(tc.path, tc.maxW); got != tc.want {
			t.Errorf("FitPath(%q, %d) = %q, want %q", tc.path, tc.maxW, got, tc.want)
		}
	}
}

func TestGroupByProject(t *testing.T) {
	type entry struct {
		title string
		repo  string
	}
	in := []entry{
		{"unlinked 1", ""},
		{"gantry 1", "/code/gantry/"},
		{"tracker 1", "/code/tracker"},
		{"gantry 2", "/code/gantry"},
		{"unlinked 2", ""},
	}
	got := display.GroupByProject(in, func(e entry) string { return e.repo })
	want := []display.Group[entry]{
		{Name: "gantry", Path: "/code/gantry", Items: []entry{{"gantry 1", "/code/gantry/"}, {"gantry 2", "/code/gantry"}}},
		{Name: "tracker", Path: "/code/tracker", Items: []entry{{"tracker 1", "/code/tracker"}}},
		{Name: "General", Path: "", Items: []entry{{"unlinked 1", ""}, {"unlinked 2", ""}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if empty := display.GroupByProject([]entry(nil), func(e entry) string { return e.repo }); len(empty) != 0 {
		t.Fatalf("empty input = %+v, want empty", empty)
	}
}

func TestItemRepoInheritsParent(t *testing.T) {
	parents := map[string]string{"P1": "/code/gantry"}
	lookup := func(id string) string { return parents[id] }
	if got := display.ItemRepo("/code/own", "P1", lookup); got != "/code/own" {
		t.Errorf("own repo overridden: %q", got)
	}
	if got := display.ItemRepo("", "P1", lookup); got != "/code/gantry" {
		t.Errorf("parent repo not inherited: %q", got)
	}
	if got := display.ItemRepo("", "missing", lookup); got != "" {
		t.Errorf("missing parent returned %q", got)
	}
	if got := display.ItemRepo("", "P1", nil); got != "" {
		t.Errorf("nil lookup returned %q", got)
	}
}
