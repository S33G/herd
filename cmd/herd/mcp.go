package main

import (
	"context"
	"io"
	"os"

	"herd/internal/git"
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
	s := &mcp.Server{Version: version, Tool: *tool, Repo: git.Root(e.cwd), Report: client(e).Report}
	return s.Serve(context.Background(), mcpStdin, e.stdout)
}
