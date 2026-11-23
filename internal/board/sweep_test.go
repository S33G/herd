package board_test

import (
	"testing"
	"time"

	"herd/internal/board"
	"herd/internal/clock"
	"herd/internal/lifecycle"
)

var monday = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)

const defaultTimeout = 72 * time.Hour

func TestSweepLeavesRecentlyActiveCardsInDoing(t *testing.T) {
	c := clock.NewFake(monday)
	cards := []board.Card{{ID: "a", State: lifecycle.Moving, LastActivity: monday}}

	c.Advance(71 * time.Hour)
	moved := board.Sweep(c.Now(), cards, defaultTimeout)

	if len(moved) != 0 {
		t.Fatalf("moved %d cards, want 0", len(moved))
	}
	if cards[0].State != lifecycle.Moving {
		t.Fatalf("state = %s, want moving", cards[0].State)
	}
}

func TestSweepMovesQuietCardsBackToTodoAsGoingCold(t *testing.T) {
	c := clock.NewFake(monday)
	cards := []board.Card{{
		ID: "a", State: lifecycle.Moving, LastActivity: monday, Next: "run tests",
	}}

	c.Advance(defaultTimeout)
	moved := board.Sweep(c.Now(), cards, defaultTimeout)

	if len(moved) != 1 || moved[0] != "a" {
		t.Fatalf("moved = %v, want [a]", moved)
	}
	got := cards[0]
	if got.State != lifecycle.GoingCold {
		t.Errorf("state = %s, want going_cold", got.State)
	}
	if got.State.Column() != lifecycle.Todo {
		t.Errorf("column = %s, want todo", got.State.Column())
	}
	if got.Breadcrumb != "next: run tests" {
		t.Errorf("breadcrumb = %q, want %q", got.Breadcrumb, "next: run tests")
	}
}

func TestSweepAlsoTimesOutNeedsYou(t *testing.T) {
	cards := []board.Card{{ID: "a", State: lifecycle.NeedsYou, LastActivity: monday}}

	board.Sweep(monday.Add(defaultTimeout), cards, defaultTimeout)

	if cards[0].State != lifecycle.GoingCold {
		t.Fatalf("state = %s, want going_cold", cards[0].State)
	}
}

func TestSweepHonoursPerCardTimeout(t *testing.T) {
	cards := []board.Card{{
		ID: "a", State: lifecycle.Moving, LastActivity: monday, Timeout: 24 * time.Hour,
	}}

	board.Sweep(monday.Add(25*time.Hour), cards, defaultTimeout)

	if cards[0].State != lifecycle.GoingCold {
		t.Fatalf("state = %s, want going_cold after the card's own 24h timeout", cards[0].State)
	}
}

func TestSweepNeverTouchesCardsOutsideDoing(t *testing.T) {
	cards := []board.Card{
		{ID: "backlog", State: lifecycle.Captured, LastActivity: monday},
		{ID: "parked", State: lifecycle.Parked, LastActivity: monday},
		{ID: "done", State: lifecycle.Done, LastActivity: monday},
	}

	moved := board.Sweep(monday.Add(365*24*time.Hour), cards, defaultTimeout)

	if len(moved) != 0 {
		t.Fatalf("moved %v; a backlog must never nag", moved)
	}
}

func TestSweepKeepsBreadcrumbWhenThereIsNoNextStep(t *testing.T) {
	cards := []board.Card{{ID: "a", State: lifecycle.Moving, LastActivity: monday}}

	board.Sweep(monday.Add(defaultTimeout), cards, defaultTimeout)

	if cards[0].Breadcrumb != "" {
		t.Fatalf("breadcrumb = %q, want empty when no next step is known", cards[0].Breadcrumb)
	}
}
