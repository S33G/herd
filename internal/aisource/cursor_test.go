package aisource_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"herd/internal/aisource"
	"herd/internal/clock"
	"herd/internal/contract"
)

// cursorDB makes a state.vscdb shaped like Cursor's.
func cursorDB(t *testing.T) (dir string, db *sql.DB) {
	t.Helper()
	dir = t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "state.vscdb"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, q := range []string{
		`CREATE TABLE cursorDiskKV (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB)`,
		`CREATE TABLE composerHeaders (composerId TEXT PRIMARY KEY, workspaceId TEXT, createdAt INTEGER, lastUpdatedAt INTEGER,
		  isArchived INTEGER, isSubagent INTEGER, recency INTEGER, checkpointAt INTEGER, value TEXT, subagentTypeName TEXT)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return dir, db
}

func putComposer(t *testing.T, db *sql.DB, id string, at time.Time, sub int, repo string, added, removed int, name string, todos []map[string]any) {
	t.Helper()
	header, _ := json.Marshal(map[string]any{
		"composerId": id, "totalLinesAdded": added, "totalLinesRemoved": removed,
		"trackedGitRepos": []any{map[string]any{"repoPath": repo, "branches": []any{
			map[string]any{"branchName": "main", "lastInteractionAt": at.Add(-time.Hour).UnixMilli()},
			map[string]any{"branchName": "feat/x", "lastInteractionAt": at.UnixMilli()},
		}}},
	})
	data, _ := json.Marshal(map[string]any{"composerId": id, "name": name, "todos": todos, "text": "a prompt Herd never keeps"})
	if _, err := db.Exec(`INSERT OR REPLACE INTO composerHeaders (composerId, lastUpdatedAt, isSubagent, value) VALUES (?, ?, ?, ?)`, id, at.UnixMilli(), sub, string(header)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO cursorDiskKV (key, value) VALUES (?, ?)`, "composerData:"+id, data); err != nil {
		t.Fatal(err)
	}
}

func TestCursorChatsAndPlans(t *testing.T) {
	root, _ := repo(t)
	dir, db := cursorDB(t)
	todos := []map[string]any{
		{"id": "1", "content": "Write the parser", "status": "completed"},
		{"id": "2", "content": "Test it", "status": "in_progress"},
	}
	putComposer(t, db, "c1", t0, 0, root, 40, 10, "Parser work", todos)
	putComposer(t, db, "c2", t0, 1, root, 5, 0, "a subagent", nil)

	b := &marks{}
	got := collect(t, &aisource.Cursor{Dir: dir, Clock: clock.NewFake(t0), Marks: b}, 2)
	plan, session := got[0], got[1]
	if plan.Kind != contract.EventPlan || plan.Tool != "cursor" || plan.Session != "c1" || plan.Title != "Parser work" ||
		plan.Text != "- [x] Write the parser\n- [ ] Test it" || plan.Repo != root || plan.Branch != "feat/x" {
		t.Fatalf("plan = %+v", plan)
	}
	if session.Kind != contract.EventSession || session.Added != 40 || session.Removed != 10 || session.Tokens != 0 || !session.Time.Equal(t0) {
		t.Fatalf("session = %+v", session)
	}

	// Later: only the change in lines counts, and an unchanged plan isn't sent again.
	putComposer(t, db, "c1", t0.Add(time.Hour), 0, root, 55, 12, "Parser work", todos)
	got = collect(t, &aisource.Cursor{Dir: dir, Clock: clock.NewFake(t0), Marks: b}, 1)
	if got[0].Kind != contract.EventSession || got[0].Added != 15 || got[0].Removed != 2 {
		t.Fatalf("later = %+v", got[0])
	}
}

func TestCursorWithoutItsDatabaseIsQuiet(t *testing.T) {
	src := &aisource.Cursor{Dir: t.TempDir(), Clock: clock.NewFake(t0), Marks: &marks{}}
	ctx, cancel := contextWithEvents(t, src)
	defer cancel()
	if got := ctx(); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}
