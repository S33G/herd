package tui

import (
	"context"

	"herd/internal/api"
)

// Backend is what the TUI needs from the daemon. *api.Client is one; tests
// use a fake.
type Backend interface {
	Board(ctx context.Context, space string, parked bool) (api.Board, error)
	List(ctx context.Context, o api.ListOptions) ([]api.Item, error)
	Search(ctx context.Context, o api.SearchOptions) ([]api.Item, error)
	LooseEnds(ctx context.Context) ([]api.LooseEnd, error)
	Add(ctx context.Context, r api.AddRequest) (api.Item, error)
	Move(ctx context.Context, ref, state, reason string) (api.Item, error)
	Undo(ctx context.Context, ref string) (api.Item, error)
	Edit(ctx context.Context, ref string, r api.EditRequest) (api.Item, error)
	DismissLooseEnd(ctx context.Context, id string) error
	LinkLooseEnd(ctx context.Context, id, task string) (api.Item, error)
	Promote(ctx context.Context, ref string) (api.Item, error)
	File(ctx context.Context, ref, parent string) (api.Item, error)
	Clear(ctx context.Context, ref string) error
	Keep(ctx context.Context, ref string) (api.Item, error)
	DismissAuto(ctx context.Context, ref string) error
	Nudge(ctx context.Context, space string) (*api.Nudge, error)
	AnswerNudge(ctx context.Context, ref string, a api.AnswerRequest) (api.Item, error)
	Timeboxes(ctx context.Context) ([]api.Timebox, error)
	Timebox(ctx context.Context, ref string, r api.TimeboxRequest) (api.Timebox, error)
	Resume(ctx context.Context, ref string) (api.Resume, error)
	Recap(ctx context.Context, o api.RecapOptions) (api.Recap, error)
	Churn(ctx context.Context, back int) (api.Churn, error)
	Export(ctx context.Context, ref string) (api.Export, error)
	Send(ctx context.Context, ref string, r api.SendRequest) (api.SendReply, error)
	Events(ctx context.Context) (<-chan api.Event, error)
	Conflicts(ctx context.Context) ([]api.Conflict, error)
	Resolve(ctx context.Context, ref, body string) error
	Drift(ctx context.Context) ([]api.DriftWarning, error)
	Repos(ctx context.Context) ([]api.Repo, error)
}

var _ Backend = (*api.Client)(nil)
