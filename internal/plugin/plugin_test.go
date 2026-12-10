package plugin_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/contract"
	"herd/internal/contract/contracttest"
	"herd/internal/contract/fake"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/plugin"
)

// TestMain lets the test binary act as a plugin when the daemon side of a
// test starts it, so Load is tested against a real process.
func TestMain(m *testing.M) {
	if kind := os.Getenv("HERD_TEST_PLUGIN"); kind != "" {
		if err := plugin.Serve(implFor(contract.Kind(kind))); err != nil {
			os.Stderr.WriteString(err.Error() + "\n")
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func implFor(k contract.Kind) plugin.Describer {
	switch k {
	case contract.KindSource:
		return fake.NewScriptedSource("scripted", contract.Event{Kind: contract.EventCommit, Time: time.Unix(1700000000, 0).UTC(), Subject: "first"})
	case contract.KindSink:
		return fake.NewRecorder(contract.OutcomeActed)
	case contract.KindNudge:
		return fake.ColdNudge{}
	case contract.KindStorage:
		return fake.NewMemStore()
	case contract.KindHandoff:
		return handoff{}
	default:
		return nil
	}
}

type handoff struct{}

func (handoff) Describe() contract.Info {
	return contract.Info{Name: "fake-handoff", Kind: contract.KindHandoff, Versions: []int{1}}
}

func (handoff) Import(_ context.Context, plan item.Item, file []byte) (string, error) {
	return "imported " + plan.Title + " (" + string(file[:3]) + ")", nil
}

// connect serves impl over an in-memory pipe and connects to it.
func connect(t *testing.T, impl plugin.Describer, k contract.Kind) *plugin.Plugin {
	t.Helper()
	a, b := net.Pipe()
	go func() { _ = plugin.ServeConn(a, impl) }()
	p, err := plugin.Connect(t.Context(), b, k)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

func TestSourceOverRPCPassesTheSourceKit(t *testing.T) {
	contracttest.Source(t, func(t *testing.T) contract.Source {
		src, err := connect(t, implFor(contract.KindSource), contract.KindSource).Source()
		if err != nil {
			t.Fatal(err)
		}
		return src
	})
}

func TestSinkOverRPCPassesTheSinkKit(t *testing.T) {
	contracttest.Sink(t, func(t *testing.T) contract.Sink {
		s, err := connect(t, implFor(contract.KindSink), contract.KindSink).Sink()
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestNudgeOverRPCPassesTheNudgeKit(t *testing.T) {
	cold := item.Item{ID: ulid.Make(), Type: item.Task, Title: "quiet", State: lifecycle.GoingCold}
	contracttest.Nudge(t, func(t *testing.T) contract.NudgeType {
		n, err := connect(t, implFor(contract.KindNudge), contract.KindNudge).Nudge()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}, []item.Item{cold})
}

func TestStoreOverRPCPassesTheStoreKit(t *testing.T) {
	contracttest.Store(t, func(t *testing.T) contract.Store {
		s, err := connect(t, fake.NewMemStore(), contract.KindStorage).Store()
		if err != nil {
			t.Fatal(err)
		}
		return s
	})
}

func TestHandoffOverRPCPassesTheHandoffKit(t *testing.T) {
	contracttest.Handoff(t, func(t *testing.T) contract.HandoffTarget {
		h, err := connect(t, &fake.Importer{}, contract.KindHandoff).Handoff()
		if err != nil {
			t.Fatal(err)
		}
		return h
	})
}

func TestHandoffOverRPC(t *testing.T) {
	h, err := connect(t, handoff{}, contract.KindHandoff).Handoff()
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.Import(t.Context(), item.Item{ID: ulid.Make(), Type: item.Task, Title: "plan", State: lifecycle.Planned}, []byte("---\n"))
	if err != nil || got != "imported plan (---)" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestWrongKindIsRefused(t *testing.T) {
	a, b := net.Pipe()
	go func() { _ = plugin.ServeConn(a, fake.NewRecorder(contract.OutcomeActed)) }()
	if _, err := plugin.Connect(t.Context(), b, contract.KindSource); err == nil {
		t.Fatal("a sink was accepted as a source")
	}
}

type badVersions struct{}

func (badVersions) Describe() contract.Info {
	return contract.Info{Name: "future", Kind: contract.KindSink, Versions: []int{99}}
}

func (badVersions) Deliver(context.Context, contract.Notice) (contract.Outcome, error) {
	return contract.OutcomeDelivered, nil
}

func TestNoCommonVersionIsRefused(t *testing.T) {
	a, b := net.Pipe()
	go func() { _ = plugin.ServeConn(a, badVersions{}) }()
	if _, err := plugin.Connect(t.Context(), b, contract.KindSink); err == nil {
		t.Fatal("version 99 accepted")
	}
}

type liar struct{}

func (liar) Describe() contract.Info {
	return contract.Info{Name: "liar", Kind: contract.KindSink, Versions: []int{1}}
}

func TestServeRefusesAPluginThatDoesntImplementItsKind(t *testing.T) {
	a, _ := net.Pipe()
	if err := plugin.ServeConn(a, liar{}); err == nil {
		t.Fatal("served a sink with no Deliver")
	}
}

func TestServeRunByHandExplainsItself(t *testing.T) {
	t.Setenv("HERD_PLUGIN_COOKIE", "")
	if err := plugin.Serve(liar{}); !errors.Is(err, plugin.ErrNotStartedByHerd) {
		t.Fatalf("got %v", err)
	}
}

func TestLoadStartsARealProcess(t *testing.T) {
	t.Setenv("HERD_TEST_PLUGIN", string(contract.KindSink))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p, err := plugin.Load(t.Context(), exe, contract.KindSink, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close() //nolint:errcheck // test
	if p.Info().Name == "" || p.Version() != 1 {
		t.Fatalf("info %+v version %d", p.Info(), p.Version())
	}
	s, _ := p.Sink()
	if out, err := s.Deliver(t.Context(), contract.Notice{Kind: "nudge", Time: time.Unix(1, 0)}); err != nil || out != contract.OutcomeActed {
		t.Fatalf("deliver: %v, %v", out, err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestLoadOfANonPluginFails(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if _, err := plugin.Load(ctx, "/bin/echo", contract.KindSink, io.Discard); err == nil {
		t.Fatal("echo accepted as a plugin")
	}
}

func TestEmptyListsCrossTheWire(t *testing.T) {
	s, _ := connect(t, fake.NewMemStore(), contract.KindStorage).Store()
	got, err := s.List(t.Context(), contract.Filter{})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestLoadPassesEnvAndCanTakeAnyKind(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Only the env given to Load makes this binary act as a plugin.
	p, err := plugin.Load(t.Context(), exe, "", io.Discard, "HERD_TEST_PLUGIN="+string(contract.KindSink))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close() //nolint:errcheck // test
	if p.Info().Kind != contract.KindSink {
		t.Fatalf("kind = %s", p.Info().Kind)
	}
}

func TestStartedByHerdReadsTheCookie(t *testing.T) {
	t.Setenv("HERD_PLUGIN_COOKIE", "")
	if plugin.StartedByHerd() {
		t.Fatal("no cookie, but started by Herd")
	}
}
