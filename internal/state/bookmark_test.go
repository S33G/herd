package state_test

import "testing"

func TestBookmarks(t *testing.T) {
	db := open(t)
	ctx := t.Context()
	if v, err := db.Bookmark(ctx, "claude_code:/a.jsonl"); err != nil || v != "" {
		t.Fatalf("fresh = %q, %v", v, err)
	}
	for _, v := range []string{"120", "4096"} {
		if err := db.SetBookmark(ctx, "claude_code:/a.jsonl", v); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := db.Bookmark(ctx, "claude_code:/a.jsonl"); v != "4096" {
		t.Fatalf("got %q", v)
	}
	if v, _ := db.Bookmark(ctx, "repos_baseline"); v != "" {
		t.Fatal("bookmarks share keys with Herd's own meta")
	}
}
