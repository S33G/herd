package hostsource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// maxBody caps how much of a host's answer is read.
const maxBody = 8 << 20

// get fetches a URL with the given headers and decodes its JSON answer
// into v. Errors name the host and status, never the token.
func get(ctx context.Context, c *http.Client, host, url string, header http.Header, v any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", host, err)
	}
	req.Header = header
	if c == nil {
		c = http.DefaultClient
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach %s: %w", host, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("reading %s's answer: %w", host, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s: %s", host, resp.Status, firstLine(body))
	}
	if err := json.Unmarshal(body, v); err != nil {
		return nil, fmt.Errorf("%s's answer wasn't what Herd expected: %w", host, err)
	}
	return resp.Header, nil
}

func firstLine(b []byte) string {
	s, _, _ := strings.Cut(strings.TrimSpace(string(b)), "\n")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
