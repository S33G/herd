package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"herd/internal/contract"
	"herd/internal/core"
	"herd/internal/handoff"
	"herd/internal/item"
)

type fakeTarget struct{ got string }

func (f *fakeTarget) Describe() contract.Info {
	return contract.Info{Name: "codex", Kind: contract.KindHandoff, Versions: []int{1}}
}

func (f *fakeTarget) Import(_ context.Context, plan item.Item, file []byte) (string, error) {
	f.got = plan.Title + "|" + string(file[:3])
	return "opened in codex", nil
}

func TestSendToTool(t *testing.T) {
	repo := t.TempDir()
	out := t.TempDir()
	codex := &fakeTarget{}
	r := newRigWith(t, func(o *core.Options) {
		o.Handoff = true
		o.HandoffDir = out
		o.HandoffTargets = map[string]contract.HandoffTarget{"codex": codex}
		o.WatchedRepos = func() []string { return []string{repo} }
	})
	ctx := t.Context()
	it, _ := r.core.Add(ctx, core.AddRequest{Title: "Ops API plan", Body: "## Plan\n\n- [ ] routes\n"})

	if got := r.core.HandoffTargets(); strings.Join(got, ",") != "clipboard,editor,file,codex" {
		t.Fatalf("targets = %v", got)
	}
	_, data, err := r.core.Export(ctx, it.ShortID())
	if err != nil || !strings.HasPrefix(string(data), "---\n") || !strings.Contains(string(data), "- [ ] routes") {
		t.Fatalf("export = %q, %v", data, err)
	}

	path, err := r.core.Send(ctx, it.ShortID(), "file", "")
	if err != nil || filepath.Dir(path) != out {
		t.Fatalf("send to file = %q, %v", path, err)
	}
	if b, _ := os.ReadFile(path); string(b) != string(data) {
		t.Fatal("the file isn't the exported plan")
	}
	if _, err := r.core.Send(ctx, it.ShortID(), "file", filepath.Join(repo, "src")); !errors.Is(err, handoff.ErrInsideRepo) {
		t.Fatalf("into a repo: %v", err)
	}
	if got, err := r.core.Send(ctx, it.ShortID(), "codex", ""); err != nil || got != "opened in codex" || codex.got != "Ops API plan|---" {
		t.Fatalf("send to codex = %q, %v (%q)", got, err, codex.got)
	}
	if _, err := r.core.Send(ctx, it.ShortID(), "clipboard", ""); !errors.Is(err, core.ErrRunsWhereYouAre) {
		t.Fatalf("clipboard in the daemon: %v", err)
	}
	if _, err := r.core.Send(ctx, it.ShortID(), "fax", ""); !errors.Is(err, core.ErrNoTarget) {
		t.Fatalf("unknown target: %v", err)
	}
}

func TestSendToToolIsAModule(t *testing.T) {
	r := newRig(t)
	it, _ := r.core.Add(t.Context(), core.AddRequest{Title: "x"})
	var off *core.ModuleOffError
	if _, err := r.core.Send(t.Context(), it.ShortID(), "file", t.TempDir()); !errors.As(err, &off) || off.Key != "handoff" {
		t.Fatalf("got %v", err)
	}
	if _, _, err := r.core.Export(t.Context(), it.ShortID()); !errors.As(err, &off) {
		t.Fatalf("export: %v", err)
	}
}
