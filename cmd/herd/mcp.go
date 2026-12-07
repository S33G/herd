package main

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"herd/internal/mcp"
)

// mcpStdin is where tool calls come from; tests swap it.
var mcpStdin io.Reader = os.Stdin

// cmdMCP runs the MCP server for the tool that started it. Plans default
// to the repo the tool started it in.
func cmdMCP(e env, args []string) error {
	fs := flags("mcp")
	tool := fs.String("tool", "", "the tool's name, if not the one it gives")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errUsage
	}
	cwd, _ := os.Getwd()
	s := &mcp.Server{Version: version, Tool: *tool, Repo: repoOf(cwd), Report: client(e).Report}
	return s.Serve(context.Background(), mcpStdin, e.stdout)
}

// repoOf returns the nearest folder at or above dir that holds a .git, or
// "" if there is none. It only looks; it runs no git command.
func repoOf(dir string) string {
	for dir != "" {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir
		}
		up := filepath.Dir(dir)
		if up == dir {
			return ""
		}
		dir = up
	}
	return ""
}
