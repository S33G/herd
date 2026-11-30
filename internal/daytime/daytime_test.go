package daytime_test

import (
	"testing"
	"time"

	"herd/internal/daytime"
)

func at(h, m int) time.Time { return time.Date(2026, 12, 8, h, m, 0, 0, time.UTC) } // a Tuesday

func TestCheck(t *testing.T) {
	for _, bad := range []string{"6pm-8am", "18:00", "25:00-08:00", "weekdays", "1:00-2:00"} {
		if err := daytime.CheckQuiet(bad); err == nil {
			t.Errorf("quiet %q accepted", bad)
		}
	}
	for _, good := range []string{"", "18:00-08:30", "weekends", "12:00-13:00"} {
		if err := daytime.CheckQuiet(good); err != nil {
			t.Errorf("quiet %q: %v", good, err)
		}
	}
	if daytime.CheckClock("9am") == nil || daytime.CheckClock("09:00") != nil {
		t.Error("CheckClock")
	}
}

func TestQuiet(t *testing.T) {
	cases := []struct {
		s     string
		now   time.Time
		quiet bool
	}{
		{"18:00-08:30", at(22, 0), true},
		{"18:00-08:30", at(7, 0), true},
		{"18:00-08:30", at(8, 30), false},
		{"18:00-08:30", at(12, 0), false},
		{"12:00-13:00", at(12, 30), true},
		{"12:00-13:00", at(13, 0), false},
		{"weekends", at(12, 0), false},
		{"weekends", at(12, 0).AddDate(0, 0, 4), true}, // Saturday
		{"", at(3, 0), false},
		{"nonsense", at(3, 0), false},
	}
	for _, c := range cases {
		if got := daytime.Quiet(c.s, c.now); got != c.quiet {
			t.Errorf("Quiet(%q, %s) = %v", c.s, c.now.Format("Mon 15:04"), got)
		}
	}
}

func TestNext(t *testing.T) {
	day := 24 * time.Hour
	if got, _ := daytime.Next(at(8, 0), "09:00"); !got.Equal(at(9, 0)) {
		t.Fatalf("before = %v", got)
	}
	if got, _ := daytime.Next(at(9, 0), "09:00"); !got.Equal(at(9, 0).Add(day)) {
		t.Fatalf("on the minute = %v", got)
	}
	if got, _ := daytime.Next(at(17, 30), "09:00"); !got.Equal(at(9, 0).Add(day)) {
		t.Fatalf("after = %v", got)
	}
	if _, err := daytime.Next(at(8, 0), "9am"); err == nil {
		t.Fatal("bad time accepted")
	}
}
