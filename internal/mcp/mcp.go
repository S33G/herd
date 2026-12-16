// Package mcp is Herd's small MCP server. A tool such as an AI coding agent
// starts `herd mcp` and talks to it over standard input and output; the
// server offers two tools, report_plan and add_note, and passes what the
// tool reports to the daemon. It speaks JSON-RPC 2.0, one message per
// line, and nothing else: no resources, prompts or network listener.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"herd/internal/api"
)

// Versions are the MCP protocol versions the server speaks, newest first.
var Versions = []string{"2025-06-18", "2025-03-26", "2024-11-05"}

// maxLine caps one message, so a runaway client can't eat memory.
const maxLine = 8 << 20

// Server is one MCP session with one tool.
type Server struct {
	Version string // Herd's version, for serverInfo
	Tool    string // the reporting tool's name; empty means the client's own name
	Repo    string // the repo a plan belongs to when the tool doesn't say
	// Report passes a report to Herd.
	Report func(context.Context, api.ReportRequest) (api.ReportReply, error)

	client string
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// JSON-RPC error codes.
const (
	parseError     = -32700
	invalidRequest = -32600
	methodNotFound = -32601
	invalidParams  = -32602
)

// Serve answers requests from r on w until r ends or ctx is cancelled.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	in := bufio.NewReaderSize(r, 64<<10)
	enc := json.NewEncoder(w)
	for ctx.Err() == nil {
		line, err := readLine(in)
		if len(strings.TrimSpace(string(line))) > 0 {
			if resp, ok := s.handle(ctx, line); ok {
				if werr := enc.Encode(resp); werr != nil {
					return werr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > maxLine {
			return nil, fmt.Errorf("a message over %d bytes", maxLine)
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

// handle answers one message. Notifications get no answer.
func (s *Server) handle(ctx context.Context, line []byte) (response, bool) {
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{parseError, "not JSON"}}, true
	}
	if len(req.ID) == 0 {
		return response{}, false // a notification, which gets no answer
	}
	resp := response{JSONRPC: "2.0", ID: req.ID}
	result, rerr := s.call(ctx, req)
	if rerr != nil {
		resp.Error = rerr
	} else {
		resp.Result = result
	}
	return resp, true
}

func (s *Server) call(ctx context.Context, req request) (any, *rpcError) {
	if req.JSONRPC != "2.0" {
		return nil, &rpcError{invalidRequest, "jsonrpc must be 2.0"}
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
			ClientInfo      struct {
				Name string `json:"name"`
			} `json:"clientInfo"`
		}
		_ = json.Unmarshal(req.Params, &p)
		s.client = p.ClientInfo.Name
		version := Versions[0]
		if slices.Contains(Versions, p.ProtocolVersion) {
			version = p.ProtocolVersion
		}
		return map[string]any{
			"protocolVersion": version,
			"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
			"serverInfo":      map[string]any{"name": "herd", "version": s.Version},
			"instructions": "Report each plan you make to Herd with report_plan, and again whenever it changes, " +
				"with the same key. Use add_note for findings worth keeping. Herd never overwrites what a person wrote.",
		}, nil
	case "ping":
		return struct{}{}, nil
	case "tools/list":
		return map[string]any{"tools": tools}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{invalidParams, "bad params"}
		}
		return s.tool(ctx, p.Name, p.Arguments)
	}
	return nil, &rpcError{methodNotFound, "Herd's MCP server has no method " + req.Method}
}

type schema map[string]any

func str(desc string) schema { return schema{"type": "string", "description": desc} }

var tools = []schema{
	{
		"name":        "report_plan",
		"description": "Give Herd a plan you made, or an updated version of one. Herd keeps it as a task authored by your tool.",
		"inputSchema": schema{
			"type": "object",
			"properties": schema{
				"title":  str("A short name for the plan."),
				"plan":   str("The plan, in Markdown. A checklist works well."),
				"key":    str("Your own stable id for this plan, such as a session id or a file path, so a later report updates it. Without one, the title is used."),
				"repo":   str("The repository's absolute path, if not the one Herd was started in."),
				"branch": str("The branch the work is on, if any."),
			},
			"required": []string{"title", "plan"},
		},
	},
	{
		"name":        "add_note",
		"description": "Give Herd a note worth keeping, such as a finding or a decision, on its own or under a task.",
		"inputSchema": schema{
			"type": "object",
			"properties": schema{
				"text":  str("The note, in Markdown. Its first line is its title unless you give one."),
				"title": str("A title, if the first line isn't one."),
				"task":  str("The Herd id of the task it belongs to, as report_plan returned it."),
				"key":   str("Your own stable id for this note, so a later report updates it."),
			},
			"required": []string{"text"},
		},
	},
}

// tool runs a tool call. A failed report is a tool result with isError,
// so the calling agent sees what went wrong; an unknown tool is a protocol
// error.
func (s *Server) tool(ctx context.Context, name string, raw json.RawMessage) (any, *rpcError) {
	var a struct {
		Title, Plan, Key, Repo, Branch, Text, Task string
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, &rpcError{invalidParams, "bad arguments"}
		}
	}
	tool := s.Tool
	if tool == "" {
		tool = s.client
	}
	var req api.ReportRequest
	switch name {
	case "report_plan":
		if strings.TrimSpace(a.Title) == "" || strings.TrimSpace(a.Plan) == "" {
			return text("A title is required, and so is the plan.", true), nil
		}
		repo := a.Repo
		if repo == "" {
			repo = s.Repo
		}
		req = api.ReportRequest{Kind: "plan", Tool: tool, Key: a.Key, Title: a.Title, Text: a.Plan, Repo: repo, Branch: a.Branch}
	case "add_note":
		if strings.TrimSpace(a.Text) == "" {
			return text("The note's text is required.", true), nil
		}
		req = api.ReportRequest{Kind: "note", Tool: tool, Key: a.Key, Title: a.Title, Text: a.Text, Parent: a.Task}
	default:
		return nil, &rpcError{invalidParams, "Herd has no tool " + name}
	}
	if s.Report == nil {
		return text("Herd isn't connected.", true), nil
	}
	got, err := s.Report(ctx, req)
	if err != nil {
		return text("Herd couldn't take it: "+err.Error(), true), nil
	}
	what := map[string]string{"plan": "plan", "note": "note"}[req.Kind]
	switch {
	case got.Matched:
		return text(fmt.Sprintf("Herd saved this plan as a note (%s) under the task already on this branch, so there's one task for the work. Report again with the same key to update it.", got.Item.ShortID), false), nil
	case got.Kept:
		return text(fmt.Sprintf("Herd kept this as a note (%s), because a person has edited it in Herd since your last report.", got.Item.ShortID), false), nil
	case got.Created:
		return text(fmt.Sprintf("Herd has the %s %s (%s). Report again with the same key to update it.", what, got.Item.Title, got.Item.ShortID), false), nil
	}
	return text(fmt.Sprintf("Herd updated the %s %s (%s).", what, got.Item.Title, got.Item.ShortID), false), nil
}

func text(s string, isError bool) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": s}}, "isError": isError}
}
