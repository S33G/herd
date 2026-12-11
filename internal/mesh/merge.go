package mesh

import (
	"crypto/sha256"
	"encoding/hex"
)

// Sum is the checksum the mesh uses for bodies and files.
func Sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:16])
}

// version is one machine's copy of an item body: its stamp, the checksum
// of the body it was last agreed on, and the body.
type version struct {
	Stamp Stamp
	Base  string
	Body  string
}

func (v version) edited() bool { return Sum(v.Body) != v.Base }

// merged is how two copies of a body come together.
type merged struct {
	Body     string
	Base     string // the body both machines now agree on
	Conflict bool   // both edited while apart
	Loser    string // with a conflict, the body that didn't win, kept
}

// mergeBody decides a body. An edit made on top of the other copy wins. An
// edit beats no edit. When both machines edited while apart, the later
// stamp's body wins and the other is kept, never lost. Both machines
// reach the same answer.
func mergeBody(l, r version) merged {
	hl, hr := Sum(l.Body), Sum(r.Body)
	switch {
	case hl == hr:
		return merged{Body: l.Body, Base: hl}
	case r.Base == hl:
		return merged{Body: r.Body, Base: hr}
	case l.Base == hr:
		return merged{Body: l.Body, Base: hr}
	case !l.edited():
		return merged{Body: r.Body, Base: hr}
	case !r.edited():
		return merged{Body: l.Body, Base: l.Base}
	}
	win, lose := l, r
	if r.Stamp > l.Stamp {
		win, lose = r, l
	}
	return merged{Body: win.Body, Base: Sum(win.Body), Conflict: true, Loser: lose.Body}
}
