package contract_test

import (
	"testing"

	"herd/internal/contract"
)

func TestNegotiatePicksHighestCommonVersion(t *testing.T) {
	tests := []struct {
		core, plugin []int
		want         int
		ok           bool
	}{
		{[]int{1, 2}, []int{1, 2, 3}, 2, true},
		{[]int{1}, []int{1}, 1, true},
		{[]int{2, 3}, []int{1}, 0, false},
		{[]int{1, 2}, nil, 0, false},
	}
	for _, tt := range tests {
		got, err := contract.Negotiate(tt.core, tt.plugin)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("Negotiate(%v, %v) = %d, %v; want %d, ok=%v", tt.core, tt.plugin, got, err, tt.want, tt.ok)
		}
	}
}

func TestInfoValidate(t *testing.T) {
	good := contract.Info{Name: "git", Kind: contract.KindSource, Versions: []int{1}}
	if err := good.Validate(); err != nil {
		t.Fatalf("good info rejected: %v", err)
	}
	bad := []contract.Info{
		{Kind: contract.KindSource, Versions: []int{1}},
		{Name: "git", Kind: "teleporter", Versions: []int{1}},
		{Name: "git", Kind: contract.KindSink},
		{Name: "Has Spaces", Kind: contract.KindSink, Versions: []int{1}},
	}
	for _, in := range bad {
		if err := in.Validate(); err == nil {
			t.Errorf("Validate(%+v) succeeded, want error", in)
		}
	}
}

func TestOfferedCapabilitiesIgnoresUnknown(t *testing.T) {
	info := contract.Info{Capabilities: []string{contract.CapLive, "time-travel"}}
	if !info.Offers(contract.CapLive) {
		t.Error("should offer live")
	}
	if info.Offers(contract.CapBackfill) {
		t.Error("should not offer backfill")
	}
	if got := info.Known(); len(got) != 1 || got[0] != contract.CapLive {
		t.Errorf("Known() = %v, want [live]", got)
	}
}
