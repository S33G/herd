package nudge

import (
	"slices"
	"time"

	"herd/internal/board"
	"herd/internal/lifecycle"
)

// winWindow is how far back the digest looks for a win.
const winWindow = 7 * 24 * time.Hour

// DigestLines is the daily digest: one win, one thing waiting on you and
// one thing going cold.
type DigestLines struct {
	Win     string `json:"win"`
	Waiting string `json:"waiting"`
	Cold    string `json:"cold"`
}

// Lines returns the digest as three lines, win first.
func (d DigestLines) Lines() []string { return []string{d.Win, d.Waiting, d.Cold} }

// Digest writes the digest for a space ("" for all) as of now.
func Digest(entries []board.Entry, space string, now time.Time) DigestLines {
	var win, waiting, cold *board.Entry
	for i := range entries {
		e := &entries[i]
		if space != "" && !slices.Contains(e.Item.Spaces, space) {
			continue
		}
		switch e.Item.State {
		case lifecycle.Done:
			if now.Sub(e.LastActivity) <= winWindow && (win == nil || e.LastActivity.After(win.LastActivity)) {
				win = e
			}
		case lifecycle.NeedsYou:
			if waiting == nil || e.LastActivity.Before(waiting.LastActivity) {
				waiting = e
			}
		case lifecycle.GoingCold:
			if cold == nil || e.LastActivity.Before(cold.LastActivity) {
				cold = e
			}
		}
	}
	d := DigestLines{
		Win:     "Win: nothing finished this week yet, and that's fine.",
		Waiting: "Waiting on you: nothing.",
		Cold:    "Going cold: nothing.",
	}
	if win != nil {
		d.Win = "Win: " + win.Item.Title + " is done."
	}
	if waiting != nil {
		d.Waiting = "Waiting on you: " + waiting.Item.Title + ", for " + Days(now.Sub(waiting.LastActivity)) + "."
	}
	if cold != nil {
		d.Cold = "Going cold: " + cold.Item.Title + ", quiet for " + Days(now.Sub(cold.LastActivity)) + "."
	}
	return d
}
