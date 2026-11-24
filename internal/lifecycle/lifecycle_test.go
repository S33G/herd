package lifecycle_test

import (
	"testing"

	"herd/internal/lifecycle"
)

func TestTransitions(t *testing.T) {
	tests := []struct {
		from, to lifecycle.State
		allowed  bool
	}{
		{lifecycle.Captured, lifecycle.Planned, true},
		{lifecycle.Captured, lifecycle.Moving, true},
		{lifecycle.Captured, lifecycle.Parked, true},
		{lifecycle.Captured, lifecycle.Dropped, true},
		{lifecycle.Planned, lifecycle.Moving, true},
		{lifecycle.Planned, lifecycle.Dropped, true},
		{lifecycle.Moving, lifecycle.NeedsYou, true},
		{lifecycle.Moving, lifecycle.GoingCold, true},
		{lifecycle.Moving, lifecycle.Done, true},
		{lifecycle.NeedsYou, lifecycle.Moving, true},
		{lifecycle.NeedsYou, lifecycle.GoingCold, true},
		{lifecycle.GoingCold, lifecycle.Moving, true},
		{lifecycle.GoingCold, lifecycle.Parked, true},
		{lifecycle.GoingCold, lifecycle.Dropped, true},
		{lifecycle.Parked, lifecycle.Moving, true},
		{lifecycle.Done, lifecycle.Captured, true},
		{lifecycle.Dropped, lifecycle.Captured, true},

		{lifecycle.Captured, lifecycle.Done, false},
		{lifecycle.Captured, lifecycle.GoingCold, false},
		{lifecycle.Planned, lifecycle.GoingCold, false},
		{lifecycle.Done, lifecycle.Moving, false},
		{lifecycle.Parked, lifecycle.Done, false},
		{lifecycle.Moving, lifecycle.Moving, false},
	}

	for _, tt := range tests {
		t.Run(string(tt.from)+"->"+string(tt.to), func(t *testing.T) {
			if got := lifecycle.CanTransition(tt.from, tt.to); got != tt.allowed {
				t.Fatalf("CanTransition(%s, %s) = %v, want %v", tt.from, tt.to, got, tt.allowed)
			}
		})
	}
}

func TestColumnForEveryState(t *testing.T) {
	want := map[lifecycle.State]lifecycle.Column{
		lifecycle.Captured:  lifecycle.Todo,
		lifecycle.Planned:   lifecycle.Todo,
		lifecycle.GoingCold: lifecycle.Todo,
		lifecycle.Parked:    lifecycle.Todo,
		lifecycle.Moving:    lifecycle.Doing,
		lifecycle.NeedsYou:  lifecycle.Doing,
		lifecycle.Done:      lifecycle.DoneColumn,
		lifecycle.Dropped:   lifecycle.DoneColumn,
	}

	if len(want) != len(lifecycle.All()) {
		t.Fatalf("test covers %d states, lifecycle has %d", len(want), len(lifecycle.All()))
	}
	for _, s := range lifecycle.All() {
		if got := s.Column(); got != want[s] {
			t.Errorf("%s.Column() = %s, want %s", s, got, want[s])
		}
	}
}

func TestParseState(t *testing.T) {
	for _, s := range lifecycle.All() {
		got, err := lifecycle.ParseState(string(s))
		if err != nil || got != s {
			t.Errorf("ParseState(%q) = %q, %v", s, got, err)
		}
	}

	if _, err := lifecycle.ParseState("overdue"); err == nil {
		t.Error(`ParseState("overdue") should fail: Herd has no overdue state`)
	}
}

func FuzzParseState(f *testing.F) {
	for _, s := range lifecycle.All() {
		f.Add(string(s))
	}
	f.Add("")
	f.Add("Moving ")

	f.Fuzz(func(t *testing.T, in string) {
		s, err := lifecycle.ParseState(in)
		if err != nil {
			return
		}
		if string(s) != in {
			t.Fatalf("ParseState(%q) returned %q; a parsed state must round-trip exactly", in, s)
		}
	})
}

func TestEveryStateHasADistinctGlyphAndAColour(t *testing.T) {
	glyphs := map[string]lifecycle.State{}
	for _, s := range lifecycle.All() {
		g := s.Glyph()
		if g == "" || s.Colour() == "" {
			t.Errorf("%s: glyph %q colour %q", s, g, s.Colour())
		}
		if other, dup := glyphs[g]; dup {
			t.Errorf("%s and %s share glyph %q", s, other, g)
		}
		glyphs[g] = s
	}
}

func TestColoursFollowThePlan(t *testing.T) {
	want := map[lifecycle.State]lifecycle.Colour{lifecycle.Moving: lifecycle.Green, lifecycle.NeedsYou: lifecycle.Amber, lifecycle.GoingCold: lifecycle.Blue, lifecycle.Parked: lifecycle.Grey, lifecycle.Done: lifecycle.MutedGreen}
	for s, c := range want {
		if s.Colour() != c {
			t.Errorf("%s is %s, want %s", s, s.Colour(), c)
		}
	}
}

func TestLabelsAreHumanReadable(t *testing.T) {
	if lifecycle.NeedsYou.Label() != "Needs you" || lifecycle.GoingCold.Label() != "Going cold" || lifecycle.Moving.Label() != "Moving" {
		t.Fatalf("labels: %q %q %q", lifecycle.NeedsYou.Label(), lifecycle.GoingCold.Label(), lifecycle.Moving.Label())
	}
}
