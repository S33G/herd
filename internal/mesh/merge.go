package mesh

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
)

// Sum is the checksum the mesh uses for bodies and files.
func Sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

// version is one machine's copy of an item body: its stamp, the checksum
// of the body it was last agreed on, the checksums of the bodies it
// descends from, and the body.
type version struct {
	Stamp Stamp
	Base  string
	Seen  []string
	Body  string
}

// saw reports whether this copy descends from the body with checksum sum.
func (v version) saw(sum string) bool {
	return v.Base == sum || slices.Contains(v.Seen, sum)
}

// Side says whose copy a merge kept.
type side int

const (
	sideLocal side = iota
	sideRemote
	sideBoth // the bodies matched
)

// merged is how two copies of a body come together.
type merged struct {
	Body     string
	Base     string // the body both machines now agree on
	Conflict bool   // both edited while apart
	Loser    string // with a conflict, the body that didn't win, kept
	From     side   // whose copy the body came from, without a conflict
}

// mergeBody decides a body. A copy that descends from the other's body
// wins: it has already taken the other into account, edits and settled
// conflicts alike. Otherwise both machines edited while apart: the later
// stamp's body wins and the other is kept, never lost. Both machines reach
// the same answer.
func mergeBody(l, r version) merged {
	hl, hr := Sum(l.Body), Sum(r.Body)
	switch {
	case hl == hr:
		return merged{Body: l.Body, Base: hl, From: sideBoth}
	case r.saw(hl):
		return merged{Body: r.Body, Base: hr, From: sideRemote}
	case l.saw(hr):
		return merged{Body: l.Body, Base: hr, From: sideLocal}
	}
	win, lose := l, r
	if r.Stamp > l.Stamp {
		win, lose = r, l
	}
	return merged{Body: win.Body, Base: Sum(win.Body), Conflict: true, Loser: lose.Body}
}

// lineage joins two copies' Seen lists with the bodies now in play, oldest
// first, keeping at most maxSeen.
func lineage(a, b []string, bodies ...string) []string {
	out := make([]string, 0, len(a)+len(b)+len(bodies))
	for _, list := range [][]string{a, b, bodies} {
		for _, h := range list {
			if !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
	}
	if len(out) > maxSeen {
		out = out[len(out)-maxSeen:]
	}
	return out
}

// maxSeen caps how many ancestor bodies a copy remembers. Forgetting one
// can only turn a merge into a conflict, never lose an edit.
const maxSeen = 64
