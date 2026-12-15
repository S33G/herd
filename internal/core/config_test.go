package core_test

import (
	"testing"

	"herd/internal/core"
)

func TestApplyConfigTogglesModulesAndPublishesEvent(t *testing.T) {
	r := newRig(t)
	ev := r.core.Subscribe(t.Context())

	if _, err := r.core.Capture(t.Context(), "quick idea"); err == nil {
		t.Fatal("expected Capture to fail while QuickCapture is off")
	}

	rc := r.core.RuntimeConfig()
	rc.QuickCapture = true
	r.core.ApplyConfig(rc)

	select {
	case got := <-ev:
		if got.Kind != core.ConfigChanged {
			t.Fatalf("event kind = %q, want %q", got.Kind, core.ConfigChanged)
		}
	default:
		t.Fatal("expected ConfigChanged event")
	}

	if _, err := r.core.Capture(t.Context(), "quick idea"); err != nil {
		t.Fatalf("Capture after enabling QuickCapture: %v", err)
	}
}
