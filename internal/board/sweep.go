// Package board holds the Todo, Doing and Done board logic.
package board

import (
	"time"

	"herd/internal/lifecycle"
)

// Card is a task as the board sees it.
type Card struct {
	ID           string
	State        lifecycle.State
	LastActivity time.Time
	// Timeout overrides the default Doing timeout when non-zero.
	Timeout time.Duration
	// Next is the next step, if known. It becomes the breadcrumb.
	Next       string
	Breadcrumb string
}

// Sweep moves cards that have sat quiet in Doing for their timeout back to
// Todo, in the Going cold state, with a breadcrumb of where they got to.
// It returns the IDs of the cards it moved, so the caller can show one
// gentle notice with an undo. Cards outside Doing are never touched, so a
// long backlog never nags.
func Sweep(now time.Time, cards []Card, defaultTimeout time.Duration) []string {
	var moved []string
	for i := range cards {
		c := &cards[i]
		if c.State.Column() != lifecycle.Doing {
			continue
		}
		timeout := defaultTimeout
		if c.Timeout > 0 {
			timeout = c.Timeout
		}
		if now.Sub(c.LastActivity) < timeout {
			continue
		}
		c.State = lifecycle.GoingCold
		if c.Next != "" {
			c.Breadcrumb = "next: " + c.Next
		}
		moved = append(moved, c.ID)
	}
	return moved
}
