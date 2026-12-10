package metrics_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"herd/internal/contract"
	"herd/internal/contract/contracttest"
	"herd/internal/metrics"
	"herd/internal/plugin"
)

var snap = metrics.Snapshot{
	Items: []metrics.Count{
		{Type: "task", State: "moving", N: 3},
		{Type: "task", State: "needs_you", N: 1},
		{Type: "note", N: 7},
	},
	LooseEnds: 13,
	Nudges:    map[string]int{"cold/snooze": 2, "needs_you/keep": 1},
	Lines:     &metrics.Lines{Added: 1000, Removed: 285},
	Tokens:    map[string]int64{"codex": 640000, "claude-code": 590000},
	Sessions:  map[string]int{"codex": 35, `odd"tool`: 1},
}

func TestRenderIsPrometheusText(t *testing.T) {
	got := metrics.Render(&snap)
	for _, want := range []string{
		"# TYPE herd_up gauge\nherd_up 1\n",
		"# TYPE herd_items gauge\n",
		`herd_items{type="note"} 7`,
		`herd_items{type="task",state="moving"} 3`,
		"herd_loose_ends 13\n",
		"# TYPE herd_nudges_total counter\n",
		`herd_nudges_total{kind="cold",answer="snooze"} 2`,
		"herd_lines_added_total 1000\n",
		"herd_lines_removed_total 285\n",
		`herd_tokens_total{tool="claude-code"} 590000`,
		`herd_session_activity_total{tool="odd\"tool"} 1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("render lacks %q:\n%s", want, got)
		}
	}
	if strings.Index(got, `tool="claude-code"`) > strings.Index(got, `tool="codex"} 640000`) {
		t.Error("labels aren't in a steady order")
	}
	if got != metrics.Render(&snap) {
		t.Error("render isn't deterministic")
	}
}

func TestPartsThatAreOffAreLeftOut(t *testing.T) {
	got := metrics.Render(&metrics.Snapshot{LooseEnds: 1})
	for _, absent := range []string{"herd_lines", "herd_tokens", "herd_session_activity"} {
		if strings.Contains(got, absent) {
			t.Errorf("render has %s while it's off:\n%s", absent, got)
		}
	}
	if !strings.Contains(metrics.Render(nil), "herd_up 0\n") {
		t.Error("no snapshot yet should say herd_up 0")
	}
}

func TestTheExporterServesTheLatestSnapshot(t *testing.T) {
	e := &metrics.Exporter{}
	srv := httptest.NewServer(e)
	defer srv.Close()
	get := func() string {
		t.Helper()
		res, err := srv.Client().Get(srv.URL + "/metrics")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close() //nolint:errcheck // test
		if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
			t.Errorf("Content-Type = %q", ct)
		}
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	if !strings.Contains(get(), "herd_up 0") {
		t.Fatal("before any snapshot")
	}
	body, _ := json.Marshal(snap)
	if out, err := e.Deliver(context.Background(), contract.Notice{Kind: metrics.NoticeKind, Text: string(body), Time: time.Unix(1, 0)}); err != nil || out != contract.OutcomeDelivered {
		t.Fatalf("Deliver = %v, %v", out, err)
	}
	if !strings.Contains(get(), "herd_loose_ends 13") {
		t.Fatal("snapshot not served")
	}
	if _, err := e.Deliver(context.Background(), contract.Notice{Kind: "nudge", Title: "x"}); err != nil {
		t.Fatalf("other notices are ignored, not refused: %v", err)
	}
	if _, err := e.Deliver(context.Background(), contract.Notice{Kind: metrics.NoticeKind, Text: "{"}); err == nil {
		t.Fatal("a bad snapshot was taken")
	}

	res, _ := srv.Client().Get(srv.URL + "/other")
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("/other = %d", res.StatusCode)
	}
	_ = res.Body.Close()
}

func TestExporterIsASink(t *testing.T) {
	contracttest.Sink(t, func(*testing.T) contract.Sink { return &metrics.Exporter{} })
}

func TestMainRunByHandExplainsItselfWithoutListening(t *testing.T) {
	t.Setenv("HERD_PLUGIN_COOKIE", "")
	if err := metrics.Main("256.0.0.1:1"); !errors.Is(err, plugin.ErrNotStartedByHerd) {
		t.Fatalf("Main by hand = %v", err)
	}
}
