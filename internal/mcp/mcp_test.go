package mcp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"herd/internal/api"
	"herd/internal/mcp"
)

type reply struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// session feeds lines to a server and returns its replies, one per line.
func session(t *testing.T, s *mcp.Server, lines ...string) []reply {
	t.Helper()
	var out strings.Builder
	if err := s.Serve(t.Context(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var got []reply
	sc := bufio.NewScanner(strings.NewReader(out.String()))
	for sc.Scan() {
		var r reply
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("not JSON: %q", sc.Text())
		}
		got = append(got, r)
	}
	return got
}

const (
	initialize  = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"Claude Code","version":"2"}}}`
	initialized = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
)

func TestHandshakeAndTools(t *testing.T) {
	got := session(t, &mcp.Server{Version: "t"}, initialize, initialized,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":4,"method":"resources/list"}`,
		`not json`)
	if len(got) != 5 {
		t.Fatalf("want 5 replies (the notification gets none), got %d", len(got))
	}
	var init struct {
		ProtocolVersion string                `json:"protocolVersion"`
		ServerInfo      struct{ Name string } `json:"serverInfo"`
		Capabilities    struct{ Tools any }   `json:"capabilities"`
	}
	_ = json.Unmarshal(got[0].Result, &init)
	if init.ProtocolVersion != "2025-06-18" || init.ServerInfo.Name != "herd" || init.Capabilities.Tools == nil {
		t.Fatalf("initialize = %s", got[0].Result)
	}
	var list struct {
		Tools []struct {
			Name        string
			InputSchema struct {
				Required []string
			}
		}
	}
	_ = json.Unmarshal(got[1].Result, &list)
	if len(list.Tools) != 2 || list.Tools[0].Name != "report_plan" || list.Tools[1].Name != "add_note" ||
		strings.Join(list.Tools[0].InputSchema.Required, ",") != "title,plan" {
		t.Fatalf("tools = %s", got[1].Result)
	}
	if string(got[2].Result) != "{}" {
		t.Fatalf("ping = %s", got[2].Result)
	}
	if got[3].Error == nil || got[3].Error.Code != -32601 {
		t.Fatalf("unknown method = %+v", got[3])
	}
	if got[4].Error == nil || got[4].Error.Code != -32700 {
		t.Fatalf("bad JSON = %+v", got[4])
	}
}

func TestAnOldProtocolVersionIsEchoedAndAnUnknownOneGetsOurs(t *testing.T) {
	old := strings.Replace(initialize, "2025-06-18", "2024-11-05", 1)
	odd := strings.Replace(initialize, "2025-06-18", "1999-01-01", 1)
	got := session(t, &mcp.Server{}, old, strings.Replace(odd, `"id":1`, `"id":2`, 1))
	if !strings.Contains(string(got[0].Result), `"2024-11-05"`) || !strings.Contains(string(got[1].Result), `"2025-06-18"`) {
		t.Fatalf("got %s / %s", got[0].Result, got[1].Result)
	}
}

func TestToolCallsReportToHerd(t *testing.T) {
	var sent []api.ReportRequest
	s := &mcp.Server{Repo: "/code/r", Report: func(_ context.Context, r api.ReportRequest) (api.ReportReply, error) {
		sent = append(sent, r)
		switch {
		case r.Title == "down":
			return api.ReportReply{}, errors.New("herd isn't running")
		case r.Kind == "note":
			return api.ReportReply{Item: api.Item{ShortID: "9a2b", Title: "60/min"}, Created: true}, nil
		case r.Key == "kept":
			return api.ReportReply{Item: api.Item{ShortID: "1c2d", Title: "codex's update"}, Kept: true}, nil
		}
		return api.ReportReply{Item: api.Item{ShortID: "7f3k", Title: r.Title}, Created: true}, nil
	}}
	call := func(id int, name, args string) string {
		return `{"jsonrpc":"2.0","id":` + string(rune('0'+id)) + `,"method":"tools/call","params":{"name":"` + name + `","arguments":` + args + `}}`
	}
	got := session(t, s, initialize,
		call(2, "report_plan", `{"title":"Ops API","plan":"- [ ] routes","key":"s1","branch":"feat/ops"}`),
		call(3, "add_note", `{"text":"60/min","task":"7f3k"}`),
		call(4, "report_plan", `{"title":"Ops API","plan":"x","key":"kept"}`),
		call(5, "report_plan", `{"title":"down","plan":"x"}`),
		call(6, "report_plan", `{"plan":"x"}`),
		call(7, "delete_everything", `{}`))
	want := api.ReportRequest{Kind: "plan", Tool: "Claude Code", Key: "s1", Title: "Ops API", Text: "- [ ] routes", Repo: "/code/r", Branch: "feat/ops"}
	if len(sent) < 2 || sent[0] != want || sent[1].Kind != "note" || sent[1].Parent != "7f3k" || sent[1].Text != "60/min" {
		t.Fatalf("sent = %+v", sent)
	}
	text := func(r reply) (string, bool) {
		var res struct {
			Content []struct{ Type, Text string }
			IsError bool `json:"isError"`
		}
		_ = json.Unmarshal(r.Result, &res)
		if len(res.Content) != 1 || res.Content[0].Type != "text" {
			t.Fatalf("result = %s", r.Result)
		}
		return res.Content[0].Text, res.IsError
	}
	for i, want := range []struct {
		has   string
		isErr bool
	}{
		{"Herd has the plan Ops API (7f3k)", false},
		{"Herd has the note 60/min (9a2b)", false},
		{"a person has edited it", false},
		{"herd isn't running", true},
		{"title is required", true},
	} {
		got, isErr := text(got[i+1])
		if !strings.Contains(got, want.has) || isErr != want.isErr {
			t.Errorf("call %d: %q (error %v), want %q", i+2, got, isErr, want.has)
		}
	}
	if got[6].Error == nil || got[6].Error.Code != -32602 {
		t.Fatalf("unknown tool = %+v", got[6])
	}
}

func TestTheToolNameCanBeSet(t *testing.T) {
	var tool string
	s := &mcp.Server{Tool: "codex", Report: func(_ context.Context, r api.ReportRequest) (api.ReportReply, error) {
		tool = r.Tool
		return api.ReportReply{}, nil
	}}
	session(t, s, initialize, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add_note","arguments":{"text":"x"}}}`)
	if tool != "codex" {
		t.Fatalf("tool = %q", tool)
	}
}

func TestAPlanMatchedToATaskSaysItBecameANote(t *testing.T) {
	s := &mcp.Server{Tool: "claude", Report: func(_ context.Context, r api.ReportRequest) (api.ReportReply, error) {
		return api.ReportReply{Item: api.Item{ShortID: "5e6f", Title: r.Title}, Created: true, Matched: true}, nil
	}}
	got := session(t, s, initialize,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"report_plan","arguments":{"title":"Routes","plan":"x","branch":"feat/ops"}}}`)
	if !strings.Contains(string(got[1].Result), "as a note (5e6f) under the task already on this branch") {
		t.Fatalf("result = %s", got[1].Result)
	}
}
