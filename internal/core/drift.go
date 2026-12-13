package core

import (
	"context"
	"encoding/json"

	"herd/internal/drift"
)

// Drift compares this machine's repos with the reports its peers sent, and
// returns a warning for each repo on more than one machine: every one when
// duplicate repo detection is on, and the ones that drifted apart when
// divergence detection is on. It never changes a repo.
func (c *Core) Drift(ctx context.Context) ([]drift.Warning, error) {
	if err := c.needMesh(); err != nil {
		return nil, err
	}
	if !c.driftOpts.Divergence && !c.driftOpts.Duplicates {
		return nil, &ModuleOffError{Module: "Cross-machine repo warnings", Key: "divergence"}
	}
	var reports []drift.Report
	if c.repoReport != nil {
		mine, err := c.repoReport(ctx)
		if err != nil {
			return nil, err
		}
		if mine.Machine == "" {
			mine.Machine = c.meshName
		}
		reports = append(reports, mine)
	}
	peers, err := c.state.MeshReports(ctx)
	if err != nil {
		return nil, err
	}
	for node, pr := range peers {
		var r drift.Report
		if json.Unmarshal([]byte(pr.Data), &r) != nil {
			continue
		}
		r.Machine = node // the name the peer was reached by, not what it claims
		if r.At.IsZero() {
			r.At = pr.At
		}
		reports = append(reports, r)
	}
	ws := drift.Find(reports, c.driftOpts)
	if ws == nil {
		ws = []drift.Warning{}
	}
	return ws, nil
}
