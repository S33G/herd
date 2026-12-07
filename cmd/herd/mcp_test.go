package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPCommandReportsAPlan(t *testing.T) {
	home := shortHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("modules:\n  mcp: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withDaemonAt(t, home)
	old := mcpStdin
	mcpStdin = strings.NewReader(strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"Codex"}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"report_plan","arguments":{"title":"Ops API","plan":"- [ ] routes"}}}`,
	}, "\n") + "\n")
	t.Cleanup(func() { mcpStdin = old })

	out, errOut, code := herd(t, home, "mcp")
	if code != 0 || !strings.Contains(out, "Herd has the plan Ops API") {
		t.Fatalf("mcp: %d %q %q", code, out, errOut)
	}
	shown, _, _ := herd(t, home, "ls")
	if !strings.Contains(shown, "Ops API") {
		t.Fatalf("plan not on the board: %q", shown)
	}
}

func TestRepoOf(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := repoOf(deep); got != repo {
		t.Fatalf("repoOf = %q, want %q", got, repo)
	}
	if got := repoOf(t.TempDir()); got != "" {
		t.Fatalf("outside a repo = %q", got)
	}
}
