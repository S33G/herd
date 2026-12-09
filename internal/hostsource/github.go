package hostsource

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// GitHub asks GitHub (or GitHub Enterprise) for open, non-draft pull
// requests whose review is requested from you or one of your teams.
type GitHub struct {
	URL    string // API root; https://api.github.com when empty
	Token  string
	Client *http.Client
}

// Name implements Host.
func (*GitHub) Name() string { return "github" }

// Reviews implements Host.
func (g *GitHub) Reviews(ctx context.Context) ([]Review, bool, error) {
	root := strings.TrimRight(g.URL, "/")
	if root == "" {
		root = "https://api.github.com"
	}
	q := url.Values{
		"q":        {"is:pr is:open review-requested:@me draft:false archived:false"},
		"per_page": {"100"},
	}
	h := http.Header{
		"Authorization":        {"Bearer " + g.Token},
		"Accept":               {"application/vnd.github+json"},
		"X-Github-Api-Version": {"2022-11-28"},
	}
	var ans struct {
		Total      int  `json:"total_count"`
		Incomplete bool `json:"incomplete_results"`
		Items      []struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			HTMLURL string `json:"html_url"`
			RepoURL string `json:"repository_url"`
		} `json:"items"`
	}
	if _, err := get(ctx, g.Client, "github", root+"/search/issues?"+q.Encode(), h, &ans); err != nil {
		return nil, false, err
	}
	out := make([]Review, 0, len(ans.Items))
	for _, it := range ans.Items {
		repo := repoName(it.RepoURL)
		out = append(out, Review{
			Key:   fmt.Sprintf("%s#%d", repo, it.Number),
			Title: fmt.Sprintf("Review #%d: %s (%s)", it.Number, strings.TrimSpace(it.Title), repo),
			URL:   it.HTMLURL,
		})
	}
	return out, !ans.Incomplete && ans.Total <= len(ans.Items), nil
}

// repoName turns .../repos/owner/name into owner/name.
func repoName(apiURL string) string {
	_, after, ok := strings.Cut(apiURL, "/repos/")
	if !ok {
		return apiURL
	}
	return after
}
