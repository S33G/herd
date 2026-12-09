package hostsource_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"herd/internal/hostsource"
)

func TestGitLabAsksForMergeRequestsYouReview(t *testing.T) {
	users := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("PRIVATE-TOKEN"); got != "tok" {
			t.Errorf("PRIVATE-TOKEN = %q", got)
		}
		switch r.URL.Path {
		case "/api/v4/user":
			users++
			_, _ = w.Write([]byte(`{"id": 42}`))
		case "/api/v4/merge_requests":
			q := r.URL.Query()
			if q.Get("reviewer_id") != "42" || q.Get("state") != "opened" || q.Get("scope") != "all" || q.Get("wip") != "no" {
				t.Errorf("query = %v", q)
			}
			if r.URL.Query().Get("page") == "" {
				w.Header().Set("X-Next-Page", "")
			}
			_, _ = w.Write([]byte(`[{"iid": 3, "title": "Bump", "web_url": "https://gitlab.example/g/r/-/merge_requests/3",
				"source_branch": "bump", "references": {"full": "g/r!3"}}]`))
		default:
			t.Errorf("asked %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	gl := &hostsource.GitLab{URL: srv.URL, Token: "tok", Client: srv.Client()}
	for range 2 {
		got, complete, err := gl.Reviews(t.Context())
		want := hostsource.Review{Key: "g/r!3", Title: "Review !3: Bump (g/r)", URL: "https://gitlab.example/g/r/-/merge_requests/3", Branch: "bump"}
		if err != nil || !complete || len(got) != 1 || got[0] != want {
			t.Fatalf("Reviews = %+v, %v, %v", got, complete, err)
		}
	}
	if users != 1 {
		t.Errorf("asked who you are %d times, want once", users)
	}
}

func TestGitLabSaysWhenThereMayBeMore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v4/user" {
			_, _ = w.Write([]byte(`{"id": 1}`))
			return
		}
		w.Header().Set("X-Next-Page", "2")
		_, _ = w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	_, complete, err := (&hostsource.GitLab{URL: srv.URL, Token: "t", Client: srv.Client()}).Reviews(t.Context())
	if err != nil || complete {
		t.Fatalf("complete = %v, %v", complete, err)
	}
}

func TestHostErrorsDontLeakTheToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "Bad credentials", http.StatusUnauthorized)
	}))
	defer srv.Close()
	for _, h := range []hostsource.Host{
		&hostsource.GitHub{URL: srv.URL, Token: "s3cret", Client: srv.Client()},
		&hostsource.GitLab{URL: srv.URL, Token: "s3cret", Client: srv.Client()},
	} {
		_, _, err := h.Reviews(t.Context())
		if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s error = %v", h.Name(), err)
		}
	}
}
