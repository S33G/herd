package lifecycle

import "strings"

// Colour is a state's colour name. Front ends map names to real colours.
type Colour string

// State colours. Going cold is blue, not red: it is information, not an
// alarm.
const (
	Plain      Colour = "plain"
	Green      Colour = "green"
	Amber      Colour = "amber"
	Blue       Colour = "blue"
	Grey       Colour = "grey"
	MutedGreen Colour = "muted_green"
)

var looks = map[State]struct {
	glyph  string
	colour Colour
}{
	Captured:  {"+", Plain},
	Planned:   {"○", Plain},
	Moving:    {"▶", Green},
	NeedsYou:  {"!", Amber},
	GoingCold: {"~", Blue},
	Parked:    {"‖", Grey},
	Done:      {"✓", MutedGreen},
	Dropped:   {"×", Grey},
}

// Glyph is a one-character mark for the state, so the board reads without
// colour.
func (s State) Glyph() string { return looks[s].glyph }

// Colour is the state's colour.
func (s State) Colour() Colour { return looks[s].colour }

// Label is the state's name for people: "Needs you", "Going cold".
func (s State) Label() string {
	l := strings.ReplaceAll(string(s), "_", " ")
	if l == "" {
		return ""
	}
	return strings.ToUpper(l[:1]) + l[1:]
}
