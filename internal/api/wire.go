package api

import (
	"fmt"
	"time"

	"herd/internal/churn"
	"herd/internal/core"
	"herd/internal/drift"
	"herd/internal/graph"
	"herd/internal/item"
	"herd/internal/mesh"
	"herd/internal/nudge"
	"herd/internal/recap"
	"herd/internal/state"
)

// Item is an item as the API sends it. Clients read items in this shape
// and change them through requests, never by sending a whole item back,
// so fields the API doesn't know about are never lost.
type Item struct {
	ID           string            `json:"id"`
	ShortID      string            `json:"short_id"`
	Type         string            `json:"type"`
	Title        string            `json:"title"`
	State        string            `json:"state,omitempty"`
	Column       string            `json:"column,omitempty"`
	Spaces       []string          `json:"spaces,omitempty"`
	Parent       string            `json:"parent,omitempty"`
	Links        map[string]string `json:"links,omitempty"`
	Origin       string            `json:"origin,omitempty"`
	Author       string            `json:"author,omitempty"`
	Created      time.Time         `json:"created"`
	Updated      time.Time         `json:"updated"`
	Breadcrumb   string            `json:"breadcrumb,omitempty"`
	DoingTimeout string            `json:"doing_timeout,omitempty"`
	Timebox      string            `json:"timebox,omitempty"`
	ParkUntil    string            `json:"park_until,omitempty"`
	DropReason   string            `json:"drop_reason,omitempty"`
	Tags         []string          `json:"tags,omitempty"`
	Private      bool              `json:"private,omitempty"`
	Plan         bool              `json:"plan,omitempty"`
	PlanSource   string            `json:"plan_source,omitempty"`
	FilePath     string            `json:"file_path,omitempty"`
	Pinned       bool              `json:"pinned,omitempty"`
	Body         string            `json:"body,omitempty"`
}

// FromItem converts a stored item to its API shape.
func FromItem(it item.Item) Item {
	out := Item{
		ID: it.ID.String(), ShortID: it.ShortID(), Type: string(it.Type), Title: it.Title,
		State: string(it.State), Spaces: it.Spaces, Parent: it.Parent, Links: it.Links,
		Origin: string(it.Origin), Author: it.Author, Created: it.Created, Updated: it.Updated,
		Breadcrumb: it.Breadcrumb, DropReason: it.DropReason, Tags: it.Tags, Private: it.Private,
		Plan: it.IsPlan(), PlanSource: it.PlanSource, Pinned: it.Pinned, Body: it.Body,
	}
	if it.State != "" {
		out.Column = string(it.State.Column())
	}
	if it.DoingTimeout != 0 {
		out.DoingTimeout = it.DoingTimeout.String()
	}
	if it.Timebox != 0 {
		out.Timebox = it.Timebox.String()
	}
	if !it.ParkUntil.IsZero() {
		out.ParkUntil = it.ParkUntil.Format(time.DateOnly)
	}
	return out
}

// AddRequest creates a task or note.
type AddRequest struct {
	Type   string            `json:"type,omitempty"`
	Title  string            `json:"title"`
	Body   string            `json:"body,omitempty"`
	Spaces []string          `json:"spaces,omitempty"`
	Tags   []string          `json:"tags,omitempty"`
	Parent string            `json:"parent,omitempty"`
	Links  map[string]string `json:"links,omitempty"`
}

// MoveRequest changes a task's state.
type MoveRequest struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

// Health is the daemon's answer to "are you there?".
type Health struct {
	Version string    `json:"version"`
	Started time.Time `json:"started"`
	Items   int       `json:"items"`
	Web     string    `json:"web,omitempty"` // the web UI's address, when it's on
}

// Error is the body of every failed request.
type Error struct {
	Error string `json:"error"`
}

// Event is one change on the live feed. ID is the item's id for item,
// nudge and time box events, and the loose end's id for loose end events;
// it is empty when no single item or loose end changed. Item is the item
// as it now stands, when the change has one. Repo is the repo path for
// repo events and for loose ends dismissed by repo.
type Event struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Item *Item  `json:"item,omitempty"`
	Repo string `json:"repo,omitempty"`
	// Digest comes with digest.ready.
	Digest *Digest `json:"digest,omitempty"`
	// From is the state Herd moved the item out of, with item.started,
	// item.finished, item.returned and item.swept.
	From string `json:"from,omitempty"`
	// Cause ("commit" or "push"), Repo and Branch say what started the
	// item, with item.started. With item.finished, Cause is "merged" and
	// Repo and Branch name the branch whose merge finished it.
	Cause  string `json:"cause,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// EditRequest changes an item. Absent fields are left alone; a link set
// to "" is removed.
type EditRequest struct {
	Title        *string           `json:"title,omitempty"`
	Body         *string           `json:"body,omitempty"`
	Spaces       *[]string         `json:"spaces,omitempty"`
	Tags         *[]string         `json:"tags,omitempty"`
	Parent       *string           `json:"parent,omitempty"`
	Links        map[string]string `json:"links,omitempty"`
	DoingTimeout *string           `json:"doing_timeout,omitempty"`
	Timebox      *string           `json:"timebox,omitempty"`
	ParkUntil    *string           `json:"park_until,omitempty"`
	Pinned       *bool             `json:"pinned,omitempty"`
	Breadcrumb   *string           `json:"breadcrumb,omitempty"`
}

// BoardEntry is a task on the board with when it last saw activity.
type BoardEntry struct {
	Item
	LastActivity time.Time `json:"last_activity,omitzero"`
}

// Board is the Today strip and the three columns.
type Board struct {
	Today []BoardEntry `json:"today"`
	Todo  []BoardEntry `json:"todo"`
	Doing []BoardEntry `json:"doing"`
	Done  []BoardEntry `json:"done"`
}

// LooseEnd is work Herd couldn't link to a task.
type LooseEnd = state.LooseEnd

// LinkRequest links a loose end to a task.
type LinkRequest struct {
	Task string `json:"task"`
}

// DismissRepoRequest hides every open loose end belonging to Repo.
type DismissRepoRequest struct {
	Repo string `json:"repo"`
}

// DismissRepoReply reports how many loose ends were dismissed.
type DismissRepoReply struct {
	Dismissed int `json:"dismissed"`
}

// Repo is a repo found by discovery.
type Repo = state.Repo

// CaptureRequest saves a half-thought to the inbox.
type CaptureRequest struct {
	Text string `json:"text"`
}

// FileRequest files a captured note under a parent.
type FileRequest struct {
	Parent string `json:"parent"`
}

// Nudge is the one question Herd is asking now.
type Nudge struct {
	Kind      string   `json:"kind"` // needs_you or going_cold
	Question  string   `json:"question"`
	Answers   []string `json:"answers"`
	QuietDays int      `json:"quiet_days"`
	Item      Item     `json:"item"`
}

// NudgeReply carries the current nudge, or null when there is none.
type NudgeReply struct {
	Nudge *Nudge `json:"nudge"`
}

// AnswerRequest answers a nudge: keep, park, drop (with a reason), snooze
// (with a time) or later.
type AnswerRequest = core.Answer

// Digest is the daily digest: a win, something waiting on you and
// something going cold.
type Digest = nudge.DigestLines

// Timebox is a task's time box as the API sends it.
type Timebox struct {
	Item             Item      `json:"item"`
	Running          bool      `json:"running"`
	BudgetSeconds    int       `json:"budget_seconds"`
	RemainingSeconds int       `json:"remaining_seconds"` // below zero once time's up
	EndsAt           time.Time `json:"ends_at,omitzero"`  // while running
}

// TimeboxRequest changes a task's time box. Action is start, pause,
// resume, extend or cancel; For is a length such as 25m, for start (where
// it may be left out to use the task's own length) and extend.
type TimeboxRequest struct {
	Action string `json:"action"`
	For    string `json:"for,omitempty"`
}

// Resume is the "pick up where I left off" view of a task.
type Resume struct {
	Task       Item     `json:"task"`
	Breadcrumb string   `json:"breadcrumb,omitempty"`
	Repo       string   `json:"repo,omitempty"`
	Branch     string   `json:"branch,omitempty"`
	Worktree   string   `json:"worktree,omitempty"`
	Commits    []Commit `json:"commits,omitempty"`
	Changes    []Change `json:"changes,omitempty"`
	LastNote   *Item    `json:"last_note,omitempty"`
	RepoError  string   `json:"repo_error,omitempty"`
}

// Commit is one commit in a resume view.
type Commit struct {
	Hash    string    `json:"hash"`
	Subject string    `json:"subject"`
	Time    time.Time `json:"time"`
}

// Change is one uncommitted file: a status code such as M or ? and its path.
type Change struct {
	Code string `json:"code"`
	Path string `json:"path"`
}

// Export is a plan in the shared item format, ready to hand to a tool.
type Export struct {
	Name     string `json:"name"`     // the file name it would have
	Markdown string `json:"markdown"` // the whole file
}

// SendRequest hands a plan to a target. Dir is for the file target; empty
// means handoff.dir.
type SendRequest struct {
	Target string `json:"target"`
	Dir    string `json:"dir,omitempty"`
}

// SendReply says where a plan went.
type SendReply struct {
	Result string `json:"result"`
}

// ReportRequest is a plan or a note from a tool, such as one reached
// through the MCP server.
type ReportRequest struct {
	Kind   string `json:"kind"` // plan or note
	Tool   string `json:"tool"`
	Key    string `json:"key,omitempty"` // the tool's own name for it, so later reports update it
	Title  string `json:"title,omitempty"`
	Text   string `json:"text,omitempty"`
	Parent string `json:"parent,omitempty"` // a note's task
	Repo   string `json:"repo,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// ReportReply says what came of a report.
type ReportReply struct {
	Item    Item `json:"item"`
	Created bool `json:"created"`
	Kept    bool `json:"kept"` // a person's edit was kept; the update is a note under it
	// Matched is true when a task was already open on the plan's repo and
	// branch, so the plan became a note under it.
	Matched bool `json:"matched,omitempty"`
}

// AutoCard is the one "Herd noticed" card: every auto-recorded task not
// yet kept or dismissed, newest first.
type AutoCard struct {
	Summary string `json:"summary"` // "Herd noticed 3 things", or empty
	Items   []Item `json:"items"`
}

// NewAutoCard builds the card from auto-recorded tasks.
func NewAutoCard(its []item.Item) AutoCard { return newAutoCard(its, FromItem) }

// newAutoCard builds the card, converting items with conv.
func newAutoCard(its []item.Item, conv func(item.Item) Item) AutoCard {
	card := AutoCard{Items: make([]Item, len(its))}
	for i, it := range its {
		card.Items[i] = conv(it)
	}
	switch len(its) {
	case 0:
	case 1:
		card.Summary = "Herd noticed 1 thing"
	default:
		card.Summary = fmt.Sprintf("Herd noticed %d things", len(its))
	}
	return card
}

// Churn is a week's tracking strip: lines added and removed, and token
// spend when that part is on.
type Churn = churn.Week

// Graph is the plan graph: one node per open task, grouped by repo.
type Graph = graph.Graph

// GraphOptions pick the space and the creator filter (people, tools, or
// empty for both).
type GraphOptions struct {
	Space string
	By    string
}

// Recap is the Friday recap; Markdown writes it for pasting.
type Recap = recap.Report

// RecapOptions pick the week, space and grouping of a recap.
type RecapOptions struct {
	Space string
	By    string // project, day or tool; empty means project
	Back  int    // weeks back; 0 is this week
}

// MeshStatus is how syncing with your other machines is going.
type MeshStatus = core.MeshStatus

// Conflict is an item edited on two machines while they were apart.
type Conflict = mesh.Conflict

// ResolveRequest settles a conflict with the body you picked or merged.
type ResolveRequest struct {
	Body string `json:"body"`
}

// DriftWarning is a repo found on more than one of your machines.
type DriftWarning = drift.Warning
