package daemon

import (
	"bufio"
	"os"
	"strings"
	"sync"

	"herd/internal/api"
	"herd/internal/clock"
)

// LogBuffer keeps the most recent daemon log lines in memory for the web
// UI's debug view.
type LogBuffer struct {
	clk   clock.Clock
	limit int
	mu    sync.Mutex
	lines []api.LogEntry
}

// NewLogBuffer returns a ring buffer holding up to limit log entries.
func NewLogBuffer(clk clock.Clock, limit int) *LogBuffer {
	if limit <= 0 {
		limit = 300
	}
	return &LogBuffer{clk: clk, limit: limit}
}

// Append adds one formatted log message with the current clock timestamp.
func (b *LogBuffer) Append(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lines = append(b.lines, api.LogEntry{At: b.clk.Now().UTC(), Message: msg})
	if len(b.lines) > b.limit {
		b.lines = b.lines[len(b.lines)-b.limit:]
	}
}

// LoadTail seeds the buffer with the last lines of path (e.g. daemon.log)
// if it exists. Missing or unreadable files are ignored.
func (b *LogBuffer) LoadTail(path string, maxLines int) {
	f, err := os.Open(path) //nolint:gosec // daemon's own log file under HERD_HOME
	if err != nil {
		return
	}
	defer f.Close() //nolint:errcheck // read-only
	var tail []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		tail = append(tail, line)
		if maxLines > 0 && len(tail) > maxLines {
			tail = tail[len(tail)-maxLines:]
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, line := range tail {
		b.lines = append(b.lines, api.LogEntry{Message: line})
	}
	if len(b.lines) > b.limit {
		b.lines = b.lines[len(b.lines)-b.limit:]
	}
}

// Lines returns a copy of the buffered entries, oldest first.
func (b *LogBuffer) Lines() []api.LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]api.LogEntry, len(b.lines))
	copy(out, b.lines)
	return out
}
