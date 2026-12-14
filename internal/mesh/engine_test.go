package mesh_test

import (
	"context"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"herd/internal/clock"
	"herd/internal/contract"
	"herd/internal/contract/fake"
	"herd/internal/item"
	"herd/internal/lifecycle"
	"herd/internal/mesh"
	"herd/internal/state"
	"herd/internal/store/fsstore"
)

type machine struct {
	name string
	clk  *clock.Fake
	dir  *fsstore.Dir
	db   *state.DB
	tr   *fake.PipeTransport
	eng  *mesh.Engine
	home string
}

func newMachine(t *testing.T, net *fake.PipeNet, name string) *machine {
	t.Helper()
	home := t.TempDir()
	dir, err := fsstore.Open(filepath.Join(home, "items"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := state.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	m := &machine{name: name, clk: clock.NewFake(start), dir: dir, db: db, tr: net.Node(name), home: home}
	m.start(t)
	return m
}

func (m *machine) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	m.eng = mesh.New(mesh.Config{
		Name: m.name, Dir: m.dir, Ledger: m.db, Clock: m.clk, Transport: m.tr,
		Report: func(context.Context) ([]byte, error) { return []byte(`{"from":"` + m.name + `"}`), nil },
		Logf:   t.Logf,
	})
	if err := m.eng.Start(ctx); err != nil {
		t.Fatal(err)
	}
}

func fleet(t *testing.T, names ...string) (*fake.PipeNet, []*machine) {
	t.Helper()
	net := fake.NewPipeNet()
	var out []*machine
	for _, n := range names {
		out = append(out, newMachine(t, net, n))
	}
	return net, out
}

// settle runs sync rounds on every machine until nothing more moves.
func settle(t *testing.T, ms ...*machine) {
	t.Helper()
	for range 4 {
		for _, m := range ms {
			m.clk.Advance(time.Second)
			m.eng.Round(t.Context())
		}
	}
}

func (m *machine) add(t *testing.T, title, body string) item.Item {
	t.Helper()
	it, err := item.New(m.clk, rand.Reader, item.Task, title)
	if err != nil {
		t.Fatal(err)
	}
	it.Body = body
	m.put(t, it)
	return it
}

func (m *machine) put(t *testing.T, it item.Item) {
	t.Helper()
	m.clk.Advance(time.Second)
	if err := m.dir.Put(t.Context(), it); err != nil {
		t.Fatal(err)
	}
}

func (m *machine) get(t *testing.T, id ulid.ULID) (item.Item, bool) {
	t.Helper()
	it, err := m.dir.Get(t.Context(), id)
	return it, err == nil
}

func TestItemsReachEveryMachine(t *testing.T) {
	_, ms := fleet(t, "laptop", "devbox", "homelab")
	it := ms[0].add(t, "Rotate the backup keys", "Old keys expire on Friday.\n")
	settle(t, ms...)
	for _, m := range ms[1:] {
		got, ok := m.get(t, it.ID)
		if !ok || got.Title != it.Title || got.Body != it.Body {
			t.Fatalf("%s has %+v (%v)", m.name, got, ok)
		}
	}
}

func TestTheLaterFrontMatterWins(t *testing.T) {
	_, ms := fleet(t, "laptop", "devbox")
	a, b := ms[0], ms[1]
	it := a.add(t, "Ops API", "")
	settle(t, a, b)

	mine, _ := a.get(t, it.ID)
	mine.Title = "Ops API v2"
	a.put(t, mine)
	b.clk.Advance(time.Hour) // devbox edits later
	theirs, _ := b.get(t, it.ID)
	theirs.State = lifecycle.Parked
	b.put(t, theirs)
	settle(t, a, b)

	for _, m := range ms {
		got, _ := m.get(t, it.ID)
		if got.State != lifecycle.Parked || got.Title != "Ops API" {
			t.Fatalf("%s: %q %s, want the later edit's front matter", m.name, got.Title, got.State)
		}
	}
}

func TestBodiesEditedWhileApartAreBothKept(t *testing.T) {
	net, ms := fleet(t, "laptop", "devbox")
	a, b := ms[0], ms[1]
	it := a.add(t, "Plan the migration", "1. Back up\n")
	settle(t, a, b)

	net.Partition("devbox")
	mine, _ := a.get(t, it.ID)
	mine.Body = "1. Back up\n2. Migrate on laptop\n"
	a.put(t, mine)
	b.clk.Advance(time.Hour)
	theirs, _ := b.get(t, it.ID)
	theirs.Body = "1. Back up\n2. Migrate on devbox\n"
	b.put(t, theirs)
	settle(t, a, b) // nothing gets through
	net.Heal("devbox")
	settle(t, a, b)

	for _, m := range ms {
		got, _ := m.get(t, it.ID)
		if got.Body != theirs.Body {
			t.Fatalf("%s body = %q, want the later one", m.name, got.Body)
		}
		cs, err := m.eng.Conflicts(t.Context())
		if err != nil || len(cs) != 1 {
			t.Fatalf("%s conflicts = %+v %v", m.name, cs, err)
		}
		if cs[0].ID != it.ID || cs[0].Other != mine.Body || cs[0].From != "laptop" || cs[0].Title != it.Title {
			t.Fatalf("%s conflict = %+v", m.name, cs[0])
		}
	}

	merged := "1. Back up\n2. Migrate on both\n"
	if err := a.eng.Resolve(t.Context(), it.ID, merged); err != nil {
		t.Fatal(err)
	}
	settle(t, a, b)
	for _, m := range ms {
		got, _ := m.get(t, it.ID)
		if got.Body != merged {
			t.Fatalf("%s body after resolving = %q", m.name, got.Body)
		}
		if cs, _ := m.eng.Conflicts(t.Context()); len(cs) != 0 {
			t.Fatalf("%s still has %+v", m.name, cs)
		}
	}
}

// Whichever machine hears of the other edit first, both edits survive: the
// later is kept and the earlier set aside, on every machine.
func TestBodiesEditedWhileApartAreBothKeptWhoeverPullsFirst(t *testing.T) {
	for _, order := range [][]int{{0, 1, 2}, {1, 0, 2}, {2, 1, 0}, {1, 2, 0}, {2, 0, 1}, {0, 2, 1}} {
		net, ms := fleet(t, "laptop", "devbox", "homelab")
		a, b := ms[0], ms[1]
		it := a.add(t, "Plan the migration", "1. Back up\n")
		settle(t, ms...)

		net.Partition("devbox")
		mine, _ := a.get(t, it.ID)
		mine.Body = "1. Back up\n2. Migrate on laptop\n"
		a.put(t, mine)
		settle(t, a, ms[2])
		for _, m := range ms {
			m.clk.Advance(time.Hour)
		}
		theirs, _ := b.get(t, it.ID)
		theirs.Body = "1. Back up\n2. Migrate on devbox\n"
		b.put(t, theirs)
		b.eng.Round(t.Context()) // devbox stamps its edit while still apart
		net.Heal("devbox")
		settle(t, ms[order[0]], ms[order[1]], ms[order[2]])

		for _, m := range ms {
			got, _ := m.get(t, it.ID)
			cs, _ := m.eng.Conflicts(t.Context())
			if got.Body != theirs.Body || len(cs) != 1 || cs[0].Other != mine.Body {
				t.Fatalf("order %v: %s has body %q and conflicts %+v; want devbox's body with laptop's set aside", order, m.name, got.Body, cs)
			}
		}
	}
}

func TestDeletesSpread(t *testing.T) {
	_, ms := fleet(t, "laptop", "devbox")
	it := ms[0].add(t, "Old note", "")
	settle(t, ms...)
	if err := ms[1].dir.Remove(t.Context(), it.ID); err != nil {
		t.Fatal(err)
	}
	settle(t, ms...)
	if _, ok := ms[0].get(t, it.ID); ok {
		t.Fatal("deleted on devbox, still on laptop")
	}
	settle(t, ms...)
	if _, ok := ms[1].get(t, it.ID); ok {
		t.Fatal("came back on devbox")
	}
}

func TestAnEditOutlivesADelete(t *testing.T) {
	net, ms := fleet(t, "laptop", "devbox")
	a, b := ms[0], ms[1]
	it := a.add(t, "Draft", "first\n")
	settle(t, a, b)
	net.Partition("devbox")
	_ = a.dir.Remove(t.Context(), it.ID)
	edited, _ := b.get(t, it.ID)
	edited.Body = "first\nsecond thoughts\n"
	b.put(t, edited)
	net.Heal("devbox")
	settle(t, a, b)
	for _, m := range ms {
		if got, ok := m.get(t, it.ID); !ok || got.Body != edited.Body {
			t.Fatalf("%s lost the edit: %q %v", m.name, got.Body, ok)
		}
	}
}

func TestNudgeMarksSpread(t *testing.T) {
	_, ms := fleet(t, "laptop", "devbox")
	until := start.Add(48 * time.Hour)
	if err := ms[0].db.SnoozeNudge(t.Context(), "01ITEM", until); err != nil {
		t.Fatal(err)
	}
	settle(t, ms...)
	marks, _ := ms[1].db.NudgeMarks(t.Context())
	if !marks["01ITEM"].SnoozedUntil.Equal(until) {
		t.Fatalf("devbox marks = %+v", marks)
	}
}

func TestReportsArriveFromPeers(t *testing.T) {
	_, ms := fleet(t, "laptop", "devbox")
	settle(t, ms...)
	got, _ := ms[1].db.MeshReports(t.Context())
	if got["laptop"].Data != `{"from":"laptop"}` {
		t.Fatalf("devbox has %+v", got)
	}
	peers, _ := ms[1].eng.Peers(t.Context())
	if len(peers) != 1 || peers[0].Name != "laptop" || peers[0].OKAt.IsZero() || peers[0].Err != "" {
		t.Fatalf("peers = %+v", peers)
	}
}

func TestAnUnreachablePeerIsReported(t *testing.T) {
	net, ms := fleet(t, "laptop", "devbox")
	settle(t, ms...)
	net.Partition("laptop")
	ms[1].eng.Round(t.Context())
	peers, _ := ms[1].eng.Peers(t.Context())
	if len(peers) != 1 || peers[0].Err == "" {
		t.Fatalf("peers = %+v", peers)
	}
}

func TestARestartPicksUpWhereItLeftOff(t *testing.T) {
	_, ms := fleet(t, "laptop", "devbox")
	a, b := ms[0], ms[1]
	it := a.add(t, "Survives restarts", "")
	settle(t, a, b)
	before, _, _ := b.db.MeshItem(t.Context(), it.ID.String())

	b.start(t) // a new engine on the same files
	settle(t, a, b)
	after, _, _ := b.db.MeshItem(t.Context(), it.ID.String())
	if after.Seq != before.Seq {
		t.Fatalf("a restart rewrote what it already had: %+v -> %+v", before, after)
	}

	b.clk = clock.NewFake(start) // and its clock went back
	b.start(t)
	got, _ := b.get(t, it.ID)
	got.Title = "Edited after the restart"
	b.put(t, got)
	settle(t, a, b)
	if mine, _ := a.get(t, it.ID); mine.Title != got.Title {
		t.Fatalf("an edit after a clock went back was lost: %q", mine.Title)
	}
}

func TestOnlyTheItemsFolderIsSynced(t *testing.T) {
	_, ms := fleet(t, "laptop", "devbox")
	settle(t, ms...)
	all, _ := ms[1].dir.List(t.Context(), contract.Filter{})
	if len(all) != 0 {
		t.Fatalf("devbox got %d items from nowhere", len(all))
	}
}
