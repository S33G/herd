package hostsource_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"herd/internal/hostsource"
)

func TestGitHubAsksForReviewRequests(t *testing.T) {
	var q string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/search/issues" {
			t.Errorf("asked %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		q = r.URL.Query().Get("q")
		_, _ = w.Write([]byte(`{"total_count": 2, "incomplete_results": false, "items": [
			{"number": 12, "title": "Fix login", "html_url": "https://github.com/o/r/pull/12", "repository_url": "https://api.github.com/repos/o/r"},
			{"number": 7, "title": "Bump", "html_url": "https://github.com/a/b/pull/7", "repository_url": "https://api.github.com/repos/a/b"}
		]}`))
	}))
	defer srv.Close()

	gh := &hostsource.GitHub{URL: srv.URL, Token: "tok", Client: srv.Client()}
	got, complete, err := gh.Reviews(t.Context())
	if err != nil || !complete || len(got) != 2 {
		t.Fatalf("Reviews = %+v, %v, %v", got, complete, err)
	}
	for _, want := range []string{"is:pr", "is:open", "review-requested:@me", "draft:false", "archived:false"} {
		if !strings.Contains(q, want) {
			t.Errorf("query %q lacks %q", q, want)
		}
	}
	want := hostsource.Review{Key: "o/r#12", Title: "Review #12: Fix login (o/r)", URL: "https://github.com/o/r/pull/12"}
	if got[0] != want || got[1].Key != "a/b#7" {
		t.Fatalf("reviews = %+v", got)
	}
}

func TestGitHubSaysWhenThereMayBeMore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"total_count": 150, "incomplete_results": false, "items": [{"number": 1, "title": "x", "html_url": "u", "repository_url": "https://api.github.com/repos/o/r"}]}`))
	}))
	defer srv.Close()
	_, complete, err := (&hostsource.GitHub{URL: srv.URL, Token: "t", Client: srv.Client()}).Reviews(t.Context())
	if err != nil || complete {
		t.Fatalf("complete = %v, %v", complete, err)
	}
}
