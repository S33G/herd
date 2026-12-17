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
		{"  /Users/cj/code/herd  ", "/Users/cj", "~/code/herd"},
		{"/Users/cj", "/Users/cj", "~"},
		{"/Users/cj/", "/Users/cj/", "~"},
		{"/Users/cj2/code/herd", "/Users/cj", "/Users/cj2/code/herd"},
		{"/code/scraper", "/Users/cj", "/code/scraper"},
		{"herd", "/Users/cj", "herd"},
		{"/Users/cj/code/herd", "", "/Users/cj/code/herd"},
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
		{"/Users/cj/code/herd/", "herd"},
		{"~/code/web-app", "web-app"},
		{"git@example.com:org/herd.git", "herd"},
		{"https://github.com/org/herd.git", "herd"},
		{"herd", "herd"},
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
		{"~/code/herd", 20, "~/code/herd"},
		{"~/code/herd", 11, "~/code/herd"},
		{"~/work/org/team/herd", 13, "…/team/herd"},
		{"~/work/org/team/herd", 10, "…/herd"},
		{"~/very-long-repository-name", 10, "…tory-name"},
		{"~/code/café-app", 10, "…/café-app"},
		{"~/code/herd", 0, ""},
		{"~/code/herd", 1, "…"},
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
		{"herd 1", "/code/herd/"},
		{"tracker 1", "/code/tracker"},
		{"herd 2", "/code/herd"},
		{"unlinked 2", ""},
	}
	got := display.GroupByProject(in, func(e entry) string { return e.repo })
	want := []display.Group[entry]{
		{Name: "herd", Path: "/code/herd", Items: []entry{{"herd 1", "/code/herd/"}, {"herd 2", "/code/herd"}}},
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
	parents := map[string]string{"P1": "/code/herd"}
	lookup := func(id string) string { return parents[id] }
	if got := display.ItemRepo("/code/own", "P1", lookup); got != "/code/own" {
		t.Errorf("own repo overridden: %q", got)
	}
	if got := display.ItemRepo("", "P1", lookup); got != "/code/herd" {
		t.Errorf("parent repo not inherited: %q", got)
	}
	if got := display.ItemRepo("", "missing", lookup); got != "" {
		t.Errorf("missing parent returned %q", got)
	}
	if got := display.ItemRepo("", "P1", nil); got != "" {
		t.Errorf("nil lookup returned %q", got)
	}
}
