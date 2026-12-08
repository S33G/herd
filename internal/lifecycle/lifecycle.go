// Package lifecycle defines the states a task moves through and which
// moves are allowed. See "Plan lifecycle" in HERD-PLAN.md.
//
// Every task has exactly one state. Parking and dropping are good
// outcomes, and there is deliberately no "overdue" or "failed" state.
package lifecycle

import "fmt"

// State is a task's lifecycle state. The string values are the ones
// written to front matter.
type State string

// The eight lifecycle states.
const (
	Captured  State = "captured"
	Planned   State = "planned"
	Moving    State = "moving"
	NeedsYou  State = "needs_you"
	GoingCold State = "going_cold"
	Parked    State = "parked"
	Done      State = "done"
	Dropped   State = "dropped"
)

// Column is a board column.
type Column string

// The three board columns.
const (
	Todo       Column = "todo"
	Doing      Column = "doing"
	DoneColumn Column = "done"
)

var all = []State{Captured, Planned, Moving, NeedsYou, GoingCold, Parked, Done, Dropped}

// All returns every state, in lifecycle order.
func All() []State { return append([]State(nil), all...) }

var transitions = map[State][]State{
	Captured:  {Planned, Moving, Parked, Dropped},
	Planned:   {Moving, Parked, Dropped},
	Moving:    {NeedsYou, GoingCold, Done},
	NeedsYou:  {Moving, GoingCold},
	GoingCold: {Moving, Parked, Dropped},
	Parked:    {Moving},
	Done:      {Captured},
	Dropped:   {Captured},
}

// CanTransition reports whether a task may move from one state to another.
func CanTransition(from, to State) bool {
	for _, s := range transitions[from] {
		if s == to {
			return true
		}
	}
	return false
}

// Column returns the board column a state is shown in.
func (s State) Column() Column {
	switch s {
	case Moving, NeedsYou:
		return Doing
	case Done, Dropped:
		return DoneColumn
	default:
		return Todo
	}
}

// ParseState parses a front-matter state value. It is exact: no trimming
// and no case folding, so what is written is what is read.
func ParseState(s string) (State, error) {
	for _, st := range all {
		if string(st) == s {
			return st, nil
		}
	}
	return "", fmt.Errorf("unknown lifecycle state %q", s)
}

// Path returns the shortest run of allowed moves from one state to
// another, not counting from itself. It never passes through Parked or
// Dropped on the way. Path to the same state is empty. ok is false when
// no such run exists.
func Path(from, to State) (path []State, ok bool) {
	if from == to {
		return nil, true
	}
	prev := map[State]State{from: from}
	queue := []State{from}
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		for _, next := range transitions[s] {
			if _, seen := prev[next]; seen {
				continue
			}
			prev[next] = s
			if next == to {
				for at := to; at != from; at = prev[at] {
					path = append([]State{at}, path...)
				}
				return path, true
			}
			if next != Parked && next != Dropped {
				queue = append(queue, next)
			}
		}
	}
	return nil, false
}
