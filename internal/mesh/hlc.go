package mesh

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"herd/internal/clock"
)

// Stamp is a hybrid logical clock reading: wall time in milliseconds, a
// counter for readings in the same millisecond, and the machine's name to
// break ties. Stamps compare as plain strings.
type Stamp string

func makeStamp(wall int64, count int, node string) Stamp {
	return Stamp(fmt.Sprintf("%013d.%05d.%s", wall, count, node))
}

func (s Stamp) parts() (wall int64, count int, node string) {
	f := strings.SplitN(string(s), ".", 3)
	if len(f) != 3 {
		return 0, 0, ""
	}
	wall, _ = strconv.ParseInt(f[0], 10, 64)
	count, _ = strconv.Atoi(f[1])
	return wall, count, f[2]
}

// Wall is the stamp's wall-clock time.
func (s Stamp) Wall() time.Time {
	w, _, _ := s.parts()
	return time.UnixMilli(w).UTC()
}

// Node is the machine that made the stamp.
func (s Stamp) Node() string {
	_, _, n := s.parts()
	return n
}

// HLC hands out stamps that always rise on one machine and never fall
// behind a stamp it has seen from another, even when clocks disagree.
type HLC struct {
	clk  clock.Clock
	node string

	mu    sync.Mutex
	wall  int64
	count int
}

// NewHLC returns a clock for one machine.
func NewHLC(clk clock.Clock, node string) *HLC { return &HLC{clk: clk, node: node} }

// Now returns a new stamp, later than every stamp made or seen so far.
func (h *HLC) Now() Stamp {
	h.mu.Lock()
	defer h.mu.Unlock()
	if now := h.clk.Now().UnixMilli(); now > h.wall {
		h.wall, h.count = now, 0
	} else {
		h.count++
	}
	return makeStamp(h.wall, h.count, h.node)
}

// Observe moves the clock past a stamp from elsewhere.
func (h *HLC) Observe(s Stamp) {
	w, c, _ := s.parts()
	h.mu.Lock()
	defer h.mu.Unlock()
	if w > h.wall || (w == h.wall && c > h.count) {
		h.wall, h.count = w, c
	}
}
