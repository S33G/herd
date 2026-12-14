package daemon

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"herd/internal/clock"
	"herd/internal/drift"
	"herd/internal/git"
)

// maxReportBranches caps how many branches of one repo a report lists.
const maxReportBranches = 50

// repoReporter describes this machine's watched repos for the other
// machines in the mesh: remote, path, and per branch the head, recent
// commits and unpushed count. Read-only git, rebuilt at most once a fresh
// window.
type repoReporter struct {
	clk     clock.Clock
	machine string
	fresh   time.Duration
	repos   func(context.Context) []string
	logf    func(string, ...any)

	mu   sync.Mutex
	at   time.Time
	last drift.Report
}

func (r *repoReporter) Report(ctx context.Context) (drift.Report, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clk.Now()
	if !r.at.IsZero() && now.Sub(r.at) < r.fresh {
		return r.last, nil
	}
	rep := drift.Report{Machine: r.machine, At: now, Repos: []drift.Repo{}}
	for _, path := range r.repos(ctx) {
		repo, err := git.Open(ctx, path, "")
		if err != nil {
			continue
		}
		s, err := repo.Snapshot(ctx)
		if err != nil {
			r.logf("repo report: %s: %v", path, err)
			continue
		}
		dr := drift.Repo{Remote: s.Remote, Path: s.Path}
		for i, b := range s.Branches {
			if i == maxReportBranches || b.Head == "" {
				break
			}
			recent, err := repo.Recent(ctx, b.Head, drift.Recent)
			if err != nil {
				continue
			}
			unpushed, _ := repo.Unpushed(ctx, b.Head)
			dr.Branches = append(dr.Branches, drift.Branch{Name: b.Name, Head: b.Head, Unpushed: unpushed, Recent: recent})
		}
		rep.Repos = append(rep.Repos, dr)
	}
	r.at, r.last = now, rep
	return rep, nil
}

// JSON is the report as the mesh sends it.
func (r *repoReporter) JSON(ctx context.Context) ([]byte, error) {
	rep, err := r.Report(ctx)
	if err != nil {
		return nil, err
	}
	return json.Marshal(rep)
}
