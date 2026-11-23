package fake_test

import (
	"testing"
	"time"

	"herd/internal/contract"
	"herd/internal/contract/contracttest"
	"herd/internal/contract/fake"
)

// The fakes are used as test doubles everywhere, so they must pass the
// same contract suites as real implementations.

func TestMemStorePassesStoreContract(t *testing.T) {
	contracttest.Store(t, func(t *testing.T) contract.Store { return fake.NewMemStore() })
}

func TestScriptedSourcePassesSourceContract(t *testing.T) {
	contracttest.Source(t, func(t *testing.T) contract.Source {
		return fake.NewScriptedSource("scripted", contract.Event{Kind: contract.EventCommit, Time: time.Unix(1, 0)})
	})
}

func TestRecorderPassesSinkContract(t *testing.T) {
	contracttest.Sink(t, func(t *testing.T) contract.Sink { return fake.NewRecorder(contract.OutcomeActed) })
}

func TestPipeTransportPassesTransportContract(t *testing.T) {
	contracttest.Transport(t, func(t *testing.T) (contract.Transport, contract.Transport, string) {
		net := fake.NewPipeNet()
		return net.Node("a"), net.Node("b"), "b"
	})
}

func TestPipeTransportCanPartition(t *testing.T) {
	n := fake.NewPipeNet()
	a, b := n.Node("a"), n.Node("b")
	ln, err := b.Listen(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	n.Partition("b")
	if _, err := a.Dial(t.Context(), "b"); err == nil {
		t.Fatal("dial succeeded across a partition")
	}
	n.Heal("b")
	go func() {
		if c, err := ln.Accept(); err == nil {
			c.Close()
		}
	}()
	c, err := a.Dial(t.Context(), "b")
	if err != nil {
		t.Fatalf("dial after heal: %v", err)
	}
	c.Close()
}
