package mesh

import "testing"

func v(stamp, base, body string) version {
	return version{Stamp: Stamp(stamp), Base: Sum(base), Body: body}
}

// seen gives a version the bodies it descends from.
func seen(ver version, bodies ...string) version {
	for _, b := range bodies {
		ver.Seen = append(ver.Seen, Sum(b))
	}
	return ver
}

func TestMergeBody(t *testing.T) {
	for _, tc := range []struct {
		name          string
		l, r          version
		body, base    string
		conflict      bool
		other, other2 string
	}{
		{"same body", v("1", "a", "b"), v("2", "x", "b"), "b", "b", false, "", ""},
		{"they built on ours", v("1", "a", "b"), v("2", "b", "c"), "c", "c", false, "", ""},
		{"they built on ours, older stamp", v("3", "a", "b"), v("2", "b", "c"), "c", "c", false, "", ""},
		{"we built on theirs", v("1", "a", "c"), v("2", "x", "a"), "c", "a", false, "", ""},
		{"only they edited", v("1", "a", "a"), v("2", "a", "b"), "b", "b", false, "", ""},
		{"only we edited", v("1", "a", "b"), v("2", "a", "a"), "b", "a", false, "", ""},
		{"both edited, they're later", v("1", "a", "mine"), v("2", "a", "theirs"), "theirs", "theirs", true, "mine", ""},
		{"both edited, we're later", v("3", "a", "mine"), v("2", "a", "theirs"), "mine", "mine", true, "theirs", ""},
		// They already set ours aside in a conflict: theirs stands, no new conflict.
		{"they settled ours", v("1", "a", "mine"), seen(v("3", "theirs", "theirs"), "a", "mine", "theirs"), "theirs", "theirs", false, "", ""},
		{"we settled theirs", seen(v("3", "mine", "mine"), "a", "mine", "theirs"), v("1", "a", "theirs"), "mine", "theirs", false, "", ""},
		// We agreed ours with a third machine; they edited the older body.
		{"edited apart through a third machine", seen(v("2", "mine", "mine"), "a", "mine"), seen(v("3", "a", "theirs"), "a", "theirs"), "theirs", "theirs", true, "mine", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mergeBody(tc.l, tc.r)
			if got.Body != tc.body || got.Base != Sum(tc.base) || got.Conflict != tc.conflict || got.Loser != tc.other {
				t.Fatalf("got %+v, want body %q base %q conflict %v loser %q", got, tc.body, tc.base, tc.conflict, tc.other)
			}
		})
	}
}

func TestMergeBodyAgreesBothWays(t *testing.T) {
	a, b := v("1", "a", "mine"), v("2", "a", "theirs")
	ab, ba := mergeBody(a, b), mergeBody(b, a)
	if ab != ba {
		t.Fatalf("machines disagree:\n%+v\n%+v", ab, ba)
	}
}
