package item_test

import (
	"os"
	"path/filepath"
	"testing"

	"herd/internal/item"
)

// The dev seed data that `task run` copies in must stay valid as the
// format changes.
func TestSeedItemsAreValidAndCanonical(t *testing.T) {
	paths, err := filepath.Glob("../../testdata/seed/items/*.md")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no seed items: %v", err)
	}
	for _, p := range paths {
		raw, err := os.ReadFile(p) //nolint:gosec // test data
		if err != nil {
			t.Fatal(err)
		}
		it, err := item.Parse(raw)
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if err := it.Validate(); err != nil {
			t.Errorf("%s: %v", p, err)
		}
		if filepath.Base(p) != it.FileName() {
			t.Errorf("%s: should be named %s", p, it.FileName())
		}
		if out, _ := item.Marshal(it); string(out) != string(raw) {
			t.Errorf("%s is not in canonical form", p)
		}
	}
}
