package mesh

import "testing"

func v(stamp, base, body string) version {
	return version{Stamp: Stamp(stamp), Base: Sum(base), Body: body}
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
