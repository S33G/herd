package board_test

import (
	"testing"

	"github.com/oklog/ulid/v2"

	"herd/internal/board"
	"herd/internal/config"
	"herd/internal/item"
)

func note(title, parent, author string) item.Item {
	return item.Item{ID: ulid.Make(), Type: item.Note, Title: title, Parent: parent, Author: author}
}

func TestNotesFollowTheToggles(t *testing.T) {
	task := item.Item{ID: ulid.Make(), Type: item.Task, Title: "t"}
	items := []item.Item{
		task,
		note("free", "", "you"),
		note("under task", task.ID.String(), "you"),
		note("from a tool", "", "tool:claude-code"),
	}
	all := config.Default().Notes
	free, nested := board.Notes(items, all, "")
	if len(free) != 2 || len(nested[task.ID.String()]) != 1 {
		t.Fatalf("all on: free %v nested %v", free, nested)
	}

	off := all
	off.FromTools = false
	if free, _ := board.Notes(items, off, ""); len(free) != 1 {
		t.Errorf("tool notes shown: %v", free)
	}
	off = all
	off.Nest = false
	if _, nested := board.Notes(items, off, ""); len(nested) != 0 {
		t.Errorf("nested shown: %v", nested)
	}
	off = all
	off.FreeFloating = false
	if free, _ := board.Notes(items, off, ""); len(free) != 0 {
		t.Errorf("free shown: %v", free)
	}
	off = all
	off.Show = false
	if free, nested := board.Notes(items, off, ""); len(free)+len(nested) != 0 {
		t.Errorf("notes shown when off")
	}
}
