// Package hostsource asks Git hosts which merge requests and reviews wait
// on you, and turns the answers into review events. It only reads, with a
// token you provide, and only when you switch a host on. See GH-1 in
// HERD-PLAN.md.
package hostsource

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"time"

	"herd/internal/clock"
	"herd/internal/contract"
)

// Review is one merge request or pull request waiting on your review.
type Review struct {
	Key    string // stable across polls, e.g. owner/repo#12
	Title  string
	URL    string
	Branch string
}

// Host is one Git host's API.
type Host interface {
	Name() string
	// Reviews returns what waits on you. complete is false when the host
	// may have more than it returned, so absent reviews prove nothing.
	Reviews(ctx context.Context) (reviews []Review, complete bool, err error)
}

// Bookmarks remembers what was waiting last time. *state.DB is one.
type Bookmarks interface {
	Bookmark(ctx context.Context, key string) (string, error)
	SetBookmark(ctx context.Context, key, value string) error
}

// Source polls a Host and emits a waiting event for each review it hasn't
// seen (or whose title changed) and a done event for each that has gone.
type Source struct {
	Host  Host
	Every time.Duration
	Clock clock.Clock
	Marks Bookmarks
	Logf  func(string, ...any)
}

// Describe implements contract.Source.
func (s *Source) Describe() contract.Info {
	return contract.Info{
		Name: s.Host.Name(), Kind: contract.KindSource, Versions: []int{1},
		Description: "Merge requests and reviews waiting on you, read from " + s.Host.Name(),
	}
}

// Start implements contract.Source.
func (s *Source) Start(ctx context.Context, emit func(contract.Event)) error {
	for {
		if err := s.look(ctx, emit); err != nil && ctx.Err() == nil && s.Logf != nil {
			s.Logf("%v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-s.Clock.After(s.Every):
		}
	}
}

func (s *Source) look(ctx context.Context, emit func(contract.Event)) error {
	reviews, complete, err := s.Host.Reviews(ctx)
	if err != nil {
		return err
	}
	key := "host:" + s.Host.Name()
	seen := map[string]string{}
	if v, err := s.Marks.Bookmark(ctx, key); err != nil {
		return err
	} else if v != "" {
		_ = json.Unmarshal([]byte(v), &seen) // a bad bookmark starts afresh
	}
	now := s.Clock.Now()
	next := map[string]string{}
	for _, r := range reviews {
		next[r.Key] = r.Title
		if seen[r.Key] == r.Title {
			continue
		}
		emit(contract.Event{
			Kind: contract.EventReview, Time: now, Source: s.Host.Name(), Session: r.Key,
			Title: r.Title, URL: r.URL, Branch: r.Branch, Subject: contract.ReviewWaiting,
		})
	}
	for _, k := range slices.Sorted(maps.Keys(seen)) {
		title := seen[k]
		if _, still := next[k]; still {
			continue
		}
		if !complete {
			next[k] = title // can't tell yet
			continue
		}
		emit(contract.Event{Kind: contract.EventReview, Time: now, Source: s.Host.Name(), Session: k, Title: title, Subject: contract.ReviewDone})
	}
	v, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return s.Marks.SetBookmark(ctx, key, string(v))
}
