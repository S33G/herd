package core

import (
	"context"

	"herd/internal/state"
)

// DiscoverRepos runs the discovery module's scan, if it is on, and
// records what it found. The first scan is a baseline; later scans publish
// RepoAdded and RepoRemoved. Discovery does not create tasks.
func (c *Core) DiscoverRepos(ctx context.Context) (state.RepoSync, error) {
	if c.findRepos == nil {
		return state.RepoSync{}, nil
	}
	found, err := c.findRepos()
	if err != nil {
		return state.RepoSync{}, err
	}
	s, err := c.state.SyncRepos(ctx, found, c.clock.Now())
	if err != nil {
		return s, err
	}
	for _, p := range s.Added {
		c.subs.publish(Event{Kind: RepoAdded, Repo: p})
	}
	for _, p := range s.Removed {
		c.subs.publish(Event{Kind: RepoRemoved, Repo: p})
	}
	return s, nil
}

// Repos lists the repos discovery knows.
func (c *Core) Repos(ctx context.Context) ([]state.Repo, error) {
	return c.state.Repos(ctx)
}

// ReviewRepos marks the discovered repos as looked over.
func (c *Core) ReviewRepos(ctx context.Context) error {
	return c.state.ReviewRepos(ctx)
}
