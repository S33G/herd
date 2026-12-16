package api_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/config"
	"herd/internal/core"
)

func writeConfigFile(t *testing.T, home, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func spacesFixture(t *testing.T) (*api.Client, string) {
	t.Helper()
	home := t.TempDir()
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)), "test")
	srv.SetConfig(home, config.Default())
	ts := newTestServer(t, srv)
	return api.NewClient(ts.URL, ts.Client()), home
}

func TestSpaceCreateListRenameDelete(t *testing.T) {
	ctx := t.Context()
	c, home := spacesFixture(t)

	if err := c.CreateSpace(ctx, "work"); err != nil {
		t.Fatalf("CreateSpace: %v", err)
	}
	if err := c.CreateSpace(ctx, "work"); err == nil {
		t.Fatal("a duplicate space was accepted")
	}
	if err := c.CreateSpace(ctx, "   "); err == nil {
		t.Fatal("an empty space name was accepted")
	}

	spaces, err := c.Spaces(ctx)
	if err != nil {
		t.Fatalf("Spaces: %v", err)
	}
	if len(spaces) != 1 || spaces[0].Name != "work" || spaces[0].Items != 0 || spaces[0].Projects != 0 {
		t.Fatalf("spaces = %+v", spaces)
	}

	it, err := c.Add(ctx, api.AddRequest{Title: "Tagged", Spaces: []string{"work"}})
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	spaces, _ = c.Spaces(ctx)
	if len(spaces) != 1 || spaces[0].Items != 1 {
		t.Fatalf("after tagging, spaces = %+v", spaces)
	}

	if _, err := c.RenameSpace(ctx, "nope", "other"); err == nil {
		t.Fatal("renaming a missing space was accepted")
	}
	if err := c.CreateSpace(ctx, "job"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RenameSpace(ctx, "work", "job"); err == nil {
		t.Fatal("renaming onto an existing space was accepted")
	}
	if _, err := c.DeleteSpace(ctx, "job"); err != nil {
		t.Fatal(err)
	}

	res, err := c.RenameSpace(ctx, "work", "job")
	if err != nil {
		t.Fatalf("RenameSpace: %v", err)
	}
	if res.Items != 1 {
		t.Fatalf("RenameSpace affected %d items, want 1", res.Items)
	}
	got, err := c.Get(ctx, it.ShortID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !slices.Equal(got.Spaces, []string{"job"}) {
		t.Fatalf("item spaces after rename = %v, want [job]", got.Spaces)
	}

	spaces, _ = c.Spaces(ctx)
	if len(spaces) != 1 || spaces[0].Name != "job" {
		t.Fatalf("registry after rename = %+v", spaces)
	}
	disk, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := disk.Spaces["job"]; !ok {
		t.Fatalf("disk config lost the new space: %+v", disk.Spaces)
	}
	if _, ok := disk.Spaces["work"]; ok {
		t.Fatalf("disk config kept the old space: %+v", disk.Spaces)
	}

	res, err = c.DeleteSpace(ctx, "job")
	if err != nil {
		t.Fatalf("DeleteSpace: %v", err)
	}
	if res.Items != 1 {
		t.Fatalf("DeleteSpace affected %d items, want 1", res.Items)
	}
	got, _ = c.Get(ctx, it.ShortID)
	if len(got.Spaces) != 0 {
		t.Fatalf("item spaces after delete = %v, want none", got.Spaces)
	}
	if _, err := c.DeleteSpace(ctx, "job"); err == nil {
		t.Fatal("deleting a missing space was accepted")
	}
	disk, _ = config.LoadUnexpanded(home)
	if _, ok := disk.Spaces["job"]; ok {
		t.Fatalf("disk config kept the deleted space: %+v", disk.Spaces)
	}
}

func TestSetProjectSpaceCascades(t *testing.T) {
	ctx := t.Context()
	c, home := spacesFixture(t)

	repo := filepath.Join(t.TempDir(), "my-app")
	if err := c.WatchProject(ctx, repo); err != nil {
		t.Fatalf("WatchProject: %v", err)
	}

	first, err := c.Add(ctx, api.AddRequest{Title: "One", Links: map[string]string{"repo": repo}, Spaces: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := c.Add(ctx, api.AddRequest{Title: "Two", Links: map[string]string{"repo": repo}, Spaces: []string{"work", "extra"}})
	if err != nil {
		t.Fatal(err)
	}
	unlinked, err := c.Add(ctx, api.AddRequest{Title: "Three", Spaces: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}

	res, err := c.SetProjectSpace(ctx, repo, "personal")
	if err != nil {
		t.Fatalf("SetProjectSpace: %v", err)
	}
	if res.Items != 2 {
		t.Fatalf("move affected %d items, want 2", res.Items)
	}
	for _, ref := range []api.Item{first, second} {
		got, _ := c.Get(ctx, ref.ShortID)
		if !slices.Equal(got.Spaces, []string{"personal"}) {
			t.Fatalf("item %q spaces = %v, want [personal]", ref.Title, got.Spaces)
		}
	}
	untouched, _ := c.Get(ctx, unlinked.ShortID)
	if !slices.Equal(untouched.Spaces, []string{"work"}) {
		t.Fatalf("unlinked item was touched: %v", untouched.Spaces)
	}

	ps, err := c.Projects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, p := range ps {
		if p.Path == repo {
			found = true
			if p.Space != "personal" {
				t.Fatalf("project space = %q, want personal", p.Space)
			}
		}
	}
	if !found {
		t.Fatal("project missing from the list")
	}

	disk, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatal(err)
	}
	if disk.ProjectSpaces[repo] != "personal" {
		t.Fatalf("disk project_spaces = %v", disk.ProjectSpaces)
	}
	if _, ok := disk.Spaces["personal"]; !ok {
		t.Fatal("the moved-to space was not registered on disk")
	}

	// Clearing the project space removes the pin but keeps item tags.
	res, err = c.SetProjectSpace(ctx, repo, "")
	if err != nil {
		t.Fatalf("SetProjectSpace clear: %v", err)
	}
	if res.Items != 0 {
		t.Fatalf("clear affected %d items, want 0", res.Items)
	}
	ps, _ = c.Projects(ctx)
	for _, p := range ps {
		if p.Path == repo && p.Space != "" {
			t.Fatalf("project space after clear = %q, want empty", p.Space)
		}
	}
	disk, _ = config.LoadUnexpanded(home)
	if _, ok := disk.ProjectSpaces[repo]; ok {
		t.Fatalf("clear left a pin on disk: %v", disk.ProjectSpaces)
	}
	got, _ := c.Get(ctx, first.ShortID)
	if !slices.Equal(got.Spaces, []string{"personal"}) {
		t.Fatalf("clear changed item tags: %v", got.Spaces)
	}
}

func TestSpaceRenameCarriesProjectPinsAndQuietHours(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	repo := filepath.Join(t.TempDir(), "my-app")
	writeConfigFile(t, home, fmt.Sprintf(`
spaces:
  work: []
project_spaces:
  %q: work
nudges:
  space_quiet_hours:
    work: weekends
`, repo))
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Time{}), "test")
	srv.SetConfig(home, config.Default())
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())

	if _, err := c.RenameSpace(ctx, "work", "job"); err != nil {
		t.Fatalf("RenameSpace: %v", err)
	}

	disk, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatal(err)
	}
	if disk.ProjectSpaces[repo] != "job" {
		t.Fatalf("project pin after rename = %q, want job", disk.ProjectSpaces[repo])
	}
	if disk.Nudges.SpaceQuietHours["job"] != "weekends" {
		t.Fatalf("quiet hours after rename = %v", disk.Nudges.SpaceQuietHours)
	}
	if _, ok := disk.Nudges.SpaceQuietHours["work"]; ok {
		t.Fatal("quiet hours kept the old space name")
	}

	spaces, err := c.Spaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(spaces) != 1 || spaces[0].Name != "job" || spaces[0].Projects != 1 {
		t.Fatalf("spaces = %+v", spaces)
	}
}

func TestSpaceDeleteDropsProjectPins(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	repo := filepath.Join(t.TempDir(), "my-app")
	writeConfigFile(t, home, fmt.Sprintf(`
spaces:
  work: []
project_spaces:
  %q: work
`, repo))
	cc := newCoreWith(t, nil)
	srv := api.NewServer(cc, clock.NewFake(time.Time{}), "test")
	srv.SetConfig(home, config.Default())
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())

	if _, err := c.DeleteSpace(ctx, "work"); err != nil {
		t.Fatalf("DeleteSpace: %v", err)
	}
	disk, err := config.LoadUnexpanded(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := disk.ProjectSpaces[repo]; ok {
		t.Fatalf("delete left a pin to the deleted space: %v", disk.ProjectSpaces)
	}
}

func TestSpaceErrorsSayConflictOrNotFound(t *testing.T) {
	ctx := t.Context()
	c, _ := spacesFixture(t)
	if err := c.CreateSpace(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateSpace(ctx, "job"); err != nil {
		t.Fatal(err)
	}
	if err := c.CreateSpace(ctx, "work"); statusOf(err) != 409 {
		t.Errorf("duplicate create = %v, want 409", err)
	}
	if _, err := c.RenameSpace(ctx, "nope", "other"); statusOf(err) != 404 {
		t.Errorf("rename missing = %v, want 404", err)
	}
	if _, err := c.RenameSpace(ctx, "work", "job"); statusOf(err) != 409 {
		t.Errorf("rename onto existing = %v, want 409", err)
	}
	if _, err := c.DeleteSpace(ctx, "nope"); statusOf(err) != 404 {
		t.Errorf("delete missing = %v, want 404", err)
	}
}

func TestSpaceNamesAreValidated(t *testing.T) {
	ctx := t.Context()
	c, home := spacesFixture(t)
	for _, bad := range []string{"", "   ", "a,b", "a\nb", "a/b", `a\b`} {
		if err := c.CreateSpace(ctx, bad); statusOf(err) != 400 {
			t.Errorf("create %q = %v, want 400", bad, err)
		}
	}
	if err := c.CreateSpace(ctx, "  home  "); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RenameSpace(ctx, "home", "a/b"); statusOf(err) != 400 {
		t.Errorf("rename to a/b = %v, want 400", err)
	}
	if _, err := c.SetProjectSpace(ctx, filepath.Join(home, "p"), "x,y"); statusOf(err) != 400 {
		t.Errorf("project space x,y = %v, want 400", err)
	}
	disk, _ := config.LoadUnexpanded(home)
	if _, ok := disk.Spaces["home"]; !ok || len(disk.Spaces) != 1 {
		t.Fatalf("disk spaces = %v, want just home", disk.Spaces)
	}
}

func TestUnregisteredSpacesCanBeRenamedAndDeleted(t *testing.T) {
	ctx := t.Context()
	c, home := spacesFixture(t)
	if err := c.CreateSpace(ctx, "work"); err != nil {
		t.Fatal(err)
	}
	it, err := c.Add(ctx, api.AddRequest{Title: "Stray", Spaces: []string{"loose"}})
	if err != nil {
		t.Fatal(err)
	}
	spaces, err := c.Spaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []api.SpaceInfo{{Name: "loose", Items: 1}, {Name: "work", Registered: true}}
	if !slices.Equal(spaces, want) {
		t.Fatalf("spaces = %+v, want %+v", spaces, want)
	}
	if _, err := c.RenameSpace(ctx, "loose", "work"); statusOf(err) != 409 {
		t.Fatalf("rename onto registered = %v, want 409", err)
	}
	res, err := c.RenameSpace(ctx, "loose", "tidy")
	if err != nil || res.Items != 1 {
		t.Fatalf("rename unregistered = %+v, %v", res, err)
	}
	got, _ := c.Get(ctx, it.ID)
	if !slices.Equal(got.Spaces, []string{"tidy"}) {
		t.Fatalf("spaces after rename = %v", got.Spaces)
	}
	if err := c.CreateSpace(ctx, "tidy"); statusOf(err) != 0 {
		t.Fatalf("registering a space only on items = %v, want it allowed", err)
	}
	if _, err := c.Add(ctx, api.AddRequest{Title: "Another", Spaces: []string{"gone"}}); err != nil {
		t.Fatal(err)
	}
	res, err = c.DeleteSpace(ctx, "gone")
	if err != nil || res.Items != 1 {
		t.Fatalf("delete unregistered = %+v, %v", res, err)
	}
	disk, _ := config.LoadUnexpanded(home)
	if len(disk.Spaces) != 2 {
		t.Fatalf("disk spaces = %v, want work and tidy", disk.Spaces)
	}
}

// collidingEntropy gives every new ID the same last characters, so short
// IDs are ambiguous.
type collidingEntropy struct{ n byte }

func (e *collidingEntropy) Read(p []byte) (int, error) {
	clear(p)
	e.n++
	p[0] = e.n
	return len(p), nil
}

func TestSpaceRenameCopesWithAmbiguousShortIDs(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	cc := newCoreWith(t, func(o *core.Options) { o.Entropy = &collidingEntropy{} })
	srv := api.NewServer(cc, clock.NewFake(time.Time{}), "test")
	srv.SetConfig(home, config.Default())
	ts := newTestServer(t, srv)
	c := api.NewClient(ts.URL, ts.Client())
	repo := map[string]string{"repo": "/code/x"}
	a, _ := c.Add(ctx, api.AddRequest{Title: "A", Spaces: []string{"work"}, Links: repo})
	b, _ := c.Add(ctx, api.AddRequest{Title: "B", Spaces: []string{"work"}, Links: repo})
	if a.ShortID != b.ShortID {
		t.Fatalf("short ids differ: %s %s", a.ShortID, b.ShortID)
	}
	res, err := c.RenameSpace(ctx, "work", "job")
	if err != nil || res.Items != 2 {
		t.Fatalf("rename = %+v, %v", res, err)
	}
	if res, err := c.SetProjectSpace(ctx, "/code/x", "home"); err != nil || res.Items != 2 {
		t.Fatalf("project space = %+v, %v", res, err)
	}
}
