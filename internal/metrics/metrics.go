// Package metrics is Herd's Prometheus exporter: the snapshot the daemon
// sends to sink plugins, its rendering as Prometheus text, and an
// Exporter that keeps the latest snapshot and serves it on /metrics. The
// herd-prometheus plugin is a thin main around it. See PM-1 in
// HERD-PLAN.md.
package metrics

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"

	"herd/internal/contract"
)

// NoticeKind is the kind of notice that carries a snapshot.
const NoticeKind = "metrics"

// DefaultAddr is where the exporter listens unless told otherwise.
const DefaultAddr = "127.0.0.1:9477"

// Count is how many items of a type are in a state. Notes have no state.
type Count struct {
	Type  string `json:"type"`
	State string `json:"state,omitempty"`
	N     int    `json:"n"`
}

// Lines are lines added and removed by every commit Herd has seen.
type Lines struct {
	Added   int64 `json:"added"`
	Removed int64 `json:"removed"`
}

// Snapshot is what Herd knows, as numbers. Lines is nil while code churn
// is off; Tokens and Sessions are nil while token spend is off.
type Snapshot struct {
	Items     []Count          `json:"items"`
	LooseEnds int              `json:"loose_ends"`
	Nudges    map[string]int   `json:"nudges,omitempty"` // "kind/answer": times answered
	Lines     *Lines           `json:"lines,omitempty"`
	Tokens    map[string]int64 `json:"tokens,omitempty"`   // per AI tool, ever
	Sessions  map[string]int   `json:"sessions,omitempty"` // session activity seen per AI tool, ever
}

// Render writes a snapshot as Prometheus text. A nil snapshot says only
// that none has arrived.
func Render(s *Snapshot) string {
	var b strings.Builder
	family(&b, "herd_up", "gauge", "Whether Herd has sent the exporter a snapshot.")
	if s == nil {
		b.WriteString("herd_up 0\n")
		return b.String()
	}
	b.WriteString("herd_up 1\n")

	family(&b, "herd_items", "gauge", "Items by type and lifecycle state.")
	items := slices.Clone(s.Items)
	slices.SortFunc(items, func(a, c Count) int {
		return strings.Compare(a.Type+"\x00"+a.State, c.Type+"\x00"+c.State)
	})
	for _, c := range items {
		labels := [][2]string{{"type", c.Type}}
		if c.State != "" {
			labels = append(labels, [2]string{"state", c.State})
		}
		sample(&b, "herd_items", labels, strconv.Itoa(c.N))
	}

	family(&b, "herd_loose_ends", "gauge", "Loose ends waiting to be linked or dismissed.")
	sample(&b, "herd_loose_ends", nil, strconv.Itoa(s.LooseEnds))

	family(&b, "herd_nudges_total", "counter", "Nudges answered, by kind and answer.")
	for _, k := range slices.Sorted(maps.Keys(s.Nudges)) {
		kind, answer, _ := strings.Cut(k, "/")
		sample(&b, "herd_nudges_total", [][2]string{{"kind", kind}, {"answer", answer}}, strconv.Itoa(s.Nudges[k]))
	}

	if s.Lines != nil {
		family(&b, "herd_lines_added_total", "counter", "Lines added by the commits Herd has seen.")
		sample(&b, "herd_lines_added_total", nil, strconv.FormatInt(s.Lines.Added, 10))
		family(&b, "herd_lines_removed_total", "counter", "Lines removed by the commits Herd has seen.")
		sample(&b, "herd_lines_removed_total", nil, strconv.FormatInt(s.Lines.Removed, 10))
	}
	if s.Tokens != nil {
		family(&b, "herd_tokens_total", "counter", "AI tokens spent, by tool; cache reads aren't counted.")
		for _, tool := range slices.Sorted(maps.Keys(s.Tokens)) {
			sample(&b, "herd_tokens_total", [][2]string{{"tool", tool}}, strconv.FormatInt(s.Tokens[tool], 10))
		}
	}
	if s.Sessions != nil {
		family(&b, "herd_session_activity_total", "counter", "Times Herd saw new activity in an AI tool's sessions, by tool.")
		for _, tool := range slices.Sorted(maps.Keys(s.Sessions)) {
			sample(&b, "herd_session_activity_total", [][2]string{{"tool", tool}}, strconv.Itoa(s.Sessions[tool]))
		}
	}
	return b.String()
}

func family(b *strings.Builder, name, typ, help string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
}

var escaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func sample(b *strings.Builder, name string, labels [][2]string, value string) {
	b.WriteString(name)
	if len(labels) > 0 {
		b.WriteByte('{')
		for i, l := range labels {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(l[0] + `="` + escaper.Replace(l[1]) + `"`)
		}
		b.WriteByte('}')
	}
	b.WriteString(" " + value + "\n")
}

// Exporter is a Sink that keeps the latest snapshot and serves it as
// Prometheus text on /metrics. Other notices are taken and ignored.
type Exporter struct {
	mu   sync.Mutex
	last *Snapshot
}

// Describe implements contract.Sink.
func (*Exporter) Describe() contract.Info {
	return contract.Info{
		Name: "prometheus", Kind: contract.KindSink, Versions: []int{1},
		Description: "Serves Herd's numbers on /metrics for Prometheus",
	}
}

// Deliver implements contract.Sink.
func (e *Exporter) Deliver(_ context.Context, n contract.Notice) (contract.Outcome, error) {
	if n.Kind != NoticeKind {
		return contract.OutcomeDelivered, nil
	}
	var s Snapshot
	if err := json.Unmarshal([]byte(n.Text), &s); err != nil {
		return "", fmt.Errorf("not a metrics snapshot: %w", err)
	}
	e.mu.Lock()
	e.last = &s
	e.mu.Unlock()
	return contract.OutcomeDelivered, nil
}

// ServeHTTP serves /metrics.
func (e *Exporter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/metrics" {
		http.NotFound(w, r)
		return
	}
	e.mu.Lock()
	s := e.last
	e.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write([]byte(Render(s)))
}
