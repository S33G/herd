package hostsource

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
)

// GitLab asks GitLab (gitlab.com or your own) for open, non-draft merge
// requests that list you as a reviewer. GitLab keeps you listed after you
// approve, so a merge request stays until it's merged, closed, or you're
// taken off it.
type GitLab struct {
	URL    string // instance root; https://gitlab.com when empty
	Token  string
	Client *http.Client

	mu sync.Mutex
	id int // your user id, asked once
}

// Name implements Host.
func (*GitLab) Name() string { return "gitlab" }

// Reviews implements Host.
func (g *GitLab) Reviews(ctx context.Context) ([]Review, bool, error) {
	root := strings.TrimRight(g.URL, "/")
	if root == "" {
		root = "https://gitlab.com"
	}
	api := root + "/api/v4"
	h := http.Header{"PRIVATE-TOKEN": {g.Token}}
	id, err := g.me(ctx, api, h)
	if err != nil {
		return nil, false, err
	}
	q := url.Values{
		"state": {"opened"}, "scope": {"all"}, "wip": {"no"},
		"reviewer_id": {strconv.Itoa(id)}, "per_page": {"100"},
	}
	var mrs []struct {
		IID    int    `json:"iid"`
		Title  string `json:"title"`
		WebURL string `json:"web_url"`
		Branch string `json:"source_branch"`
		Refs   struct {
			Full string `json:"full"`
		} `json:"references"`
	}
	hdr, err := get(ctx, g.Client, "gitlab", api+"/merge_requests?"+q.Encode(), h, &mrs)
	if err != nil {
		return nil, false, err
	}
	out := make([]Review, 0, len(mrs))
	for _, mr := range mrs {
		key := mr.Refs.Full
		repo, _, _ := strings.Cut(key, "!")
		out = append(out, Review{
			Key:    key,
			Title:  fmt.Sprintf("Review !%d: %s (%s)", mr.IID, strings.TrimSpace(mr.Title), repo),
			URL:    mr.WebURL,
			Branch: mr.Branch,
		})
	}
	return out, hdr.Get("X-Next-Page") == "", nil
}

func (g *GitLab) me(ctx context.Context, api string, h http.Header) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.id != 0 {
		return g.id, nil
	}
	var u struct {
		ID int `json:"id"`
	}
	if _, err := get(ctx, g.Client, "gitlab", api+"/user", h, &u); err != nil {
		return 0, err
	}
	if u.ID == 0 {
		return 0, fmt.Errorf("gitlab didn't say who the token belongs to")
	}
	g.id = u.ID
	return u.ID, nil
}
