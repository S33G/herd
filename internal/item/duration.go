package item

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Duration is a length of time written the friendly way: 3d, 45m, 1d12h,
// 2w. Go's time.ParseDuration has no days or weeks, which are the units
// people use for timeouts.
type Duration time.Duration

var units = []struct {
	suffix byte
	size   time.Duration
}{
	{'w', 7 * 24 * time.Hour},
	{'d', 24 * time.Hour},
	{'h', time.Hour},
	{'m', time.Minute},
	{'s', time.Second},
}

// ParseDuration parses a sequence of whole-number components, each with a
// unit of w, d, h, m or s, such as "1d12h".
func ParseDuration(s string) (Duration, error) {
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	var total time.Duration
	rest := s
	for rest != "" {
		i := 0
		for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
			i++
		}
		if i == 0 || i == len(rest) {
			return 0, fmt.Errorf("invalid duration %q: want forms like 3d, 45m or 1d12h", s)
		}
		n, err := strconv.ParseInt(rest[:i], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid duration %q: %w", s, err)
		}
		size := time.Duration(0)
		for _, u := range units {
			if rest[i] == u.suffix {
				size = u.size
			}
		}
		if size == 0 {
			return 0, fmt.Errorf("invalid duration %q: unknown unit %q", s, rest[i])
		}
		total += time.Duration(n) * size
		rest = rest[i+1:]
	}
	return Duration(total), nil
}

// String formats the duration with days, hours, minutes and seconds,
// leaving out zero parts: 1d12h, 45m.
func (d Duration) String() string {
	if d <= 0 {
		return "0s"
	}
	var b strings.Builder
	left := time.Duration(d)
	for _, u := range units[1:] { // weeks are always written as days
		if n := left / u.size; n > 0 {
			fmt.Fprintf(&b, "%d%c", n, u.suffix)
			left -= n * u.size
		}
	}
	if b.Len() == 0 {
		return "0s"
	}
	return b.String()
}
