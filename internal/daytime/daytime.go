// Package daytime reads times of day ("09:00") and quiet-hours settings
// ("18:00-08:30" or "weekends") and answers questions about them. It has
// no Herd dependencies, so config and the nudge engine can both use it.
package daytime

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Weekends is the quiet-hours setting for all of Saturday and Sunday.
const Weekends = "weekends"

// CheckClock reports whether s is a time of day such as "09:00".
func CheckClock(s string) error {
	_, err := minutes(s)
	return err
}

// CheckQuiet reports whether a quiet-hours setting can be read. Empty
// means no quiet hours.
func CheckQuiet(s string) error {
	_, _, err := parseQuiet(s)
	return err
}

// Quiet says whether now falls in a quiet-hours setting, in now's time
// zone. A range may wrap past midnight. Settings that can't be read count
// as not quiet; CheckQuiet reports them when config loads.
func Quiet(s string, now time.Time) bool {
	switch s {
	case "":
		return false
	case Weekends:
		d := now.Weekday()
		return d == time.Saturday || d == time.Sunday
	}
	from, to, err := parseQuiet(s)
	if err != nil {
		return false
	}
	m := now.Hour()*60 + now.Minute()
	if from <= to {
		return m >= from && m < to
	}
	return m >= from || m < to
}

// Next is the next time after now at the time of day at ("09:00"), in
// now's time zone.
func Next(now time.Time, at string) (time.Time, error) {
	m, err := minutes(at)
	if err != nil {
		return time.Time{}, err
	}
	y, mo, d := now.Date()
	next := time.Date(y, mo, d, m/60, m%60, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next, nil
}

func parseQuiet(s string) (from, to int, err error) {
	if s == "" || s == Weekends {
		return 0, 0, nil
	}
	a, b, ok := strings.Cut(s, "-")
	if !ok {
		return 0, 0, fmt.Errorf("quiet hours %q: want HH:MM-HH:MM or weekends", s)
	}
	if from, err = minutes(a); err != nil {
		return 0, 0, fmt.Errorf("quiet hours %q: %w", s, err)
	}
	if to, err = minutes(b); err != nil {
		return 0, 0, fmt.Errorf("quiet hours %q: %w", s, err)
	}
	return from, to, nil
}

func minutes(s string) (int, error) {
	h, m, ok := strings.Cut(s, ":")
	if !ok || len(h) != 2 || len(m) != 2 {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, fmt.Errorf("%q is not HH:MM", s)
	}
	return hh*60 + mm, nil
}
