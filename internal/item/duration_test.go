package item_test

import (
	"testing"
	"time"

	"herd/internal/item"
)

func TestParseDuration(t *testing.T) {
	tests := []struct {
		in   string
		want time.Duration
		out  string
	}{
		{"3d", 72 * time.Hour, "3d"},
		{"45m", 45 * time.Minute, "45m"},
		{"1d12h", 36 * time.Hour, "1d12h"},
		{"36h", 36 * time.Hour, "1d12h"},
		{"1h30m", 90 * time.Minute, "1h30m"},
		{"2w", 14 * 24 * time.Hour, "14d"},
	}
	for _, tt := range tests {
		d, err := item.ParseDuration(tt.in)
		if err != nil {
			t.Errorf("ParseDuration(%q): %v", tt.in, err)
			continue
		}
		if time.Duration(d) != tt.want {
			t.Errorf("ParseDuration(%q) = %v, want %v", tt.in, time.Duration(d), tt.want)
		}
		if d.String() != tt.out {
			t.Errorf("ParseDuration(%q).String() = %q, want %q", tt.in, d.String(), tt.out)
		}
	}
}

func TestParseDurationRejects(t *testing.T) {
	for _, in := range []string{"", "soon", "3x", "-1d", "d", "1.5d"} {
		if _, err := item.ParseDuration(in); err == nil {
			t.Errorf("ParseDuration(%q) succeeded, want error", in)
		}
	}
}
