package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ErrNotRunning means no daemon answered on the socket.
var ErrNotRunning = errors.New("the herd daemon isn't running (start it with `herd daemon`)")

// StatusError is a request the daemon refused.
type StatusError struct {
	Code    int
	Message string
}

func (e *StatusError) Error() string { return e.Message }

// Client talks to a running daemon.
type Client struct {
	base string
	http *http.Client
}

// Dial returns a client for the daemon listening on socket.
func Dial(socket string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}
	return &Client{base: "http://herd", http: &http.Client{Transport: tr}}
}

// NewClient returns a client for an API at base, using hc. Tests and the
// web UI's proxy use it.
func NewClient(base string, hc *http.Client) *Client {
	return &Client{base: strings.TrimSuffix(base, "/"), http: hc}
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Op == "dial" {
			return ErrNotRunning
		}
		return err
	}
	defer resp.Body.Close() //nolint:errcheck // read-only
	if resp.StatusCode >= 300 {
		var e Error
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return &StatusError{Code: resp.StatusCode, Message: e.Error}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Health checks the daemon is up.
func (c *Client) Health(ctx context.Context) (Health, error) {
	var h Health
	return h, c.do(ctx, http.MethodGet, "/v1/health", nil, &h)
}

// Add creates an item.
func (c *Client) Add(ctx context.Context, r AddRequest) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/items", r, &it)
}

// Get fetches an item by full or short id.
func (c *Client) Get(ctx context.Context, ref string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodGet, "/v1/items/"+url.PathEscape(ref), nil, &it)
}

// ListOptions narrows List.
type ListOptions struct {
	Type   string
	States []string
	Space  string
}

// List returns items, oldest first.
func (c *Client) List(ctx context.Context, o ListOptions) ([]Item, error) {
	v := url.Values{}
	set(v, "type", o.Type)
	set(v, "state", strings.Join(o.States, ","))
	set(v, "space", o.Space)
	var items []Item
	return items, c.do(ctx, http.MethodGet, "/v1/items?"+v.Encode(), nil, &items)
}

// SearchOptions is a search.
type SearchOptions struct {
	Text   string
	Type   string
	States []string
	Space  string
	Repo   string
	Limit  int
}

// Search returns matching items, best first.
func (c *Client) Search(ctx context.Context, o SearchOptions) ([]Item, error) {
	v := url.Values{}
	set(v, "q", o.Text)
	set(v, "type", o.Type)
	set(v, "state", strings.Join(o.States, ","))
	set(v, "space", o.Space)
	set(v, "repo", o.Repo)
	if o.Limit > 0 {
		v.Set("limit", fmt.Sprint(o.Limit))
	}
	var items []Item
	return items, c.do(ctx, http.MethodGet, "/v1/search?"+v.Encode(), nil, &items)
}

// Move changes a task's state.
func (c *Client) Move(ctx context.Context, ref, state, reason string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/move", MoveRequest{State: state, Reason: reason}, &it)
}

// Edit changes an item.
func (c *Client) Edit(ctx context.Context, ref string, r EditRequest) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPatch, "/v1/items/"+url.PathEscape(ref), r, &it)
}

// Undo puts a swept task back where it was.
func (c *Client) Undo(ctx context.Context, ref string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/undo", nil, &it)
}

// Board returns the Today strip and columns for a space ("" for all).
func (c *Client) Board(ctx context.Context, space string, parked bool) (Board, error) {
	v := url.Values{}
	set(v, "space", space)
	if parked {
		v.Set("parked", "1")
	}
	var b Board
	return b, c.do(ctx, http.MethodGet, "/v1/board?"+v.Encode(), nil, &b)
}

// Rescan asks the daemon to re-read item files edited outside Herd.
func (c *Client) Rescan(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/rescan", nil, nil)
}

// Events streams changes until ctx ends or the daemon goes away.
func (c *Client) Events(ctx context.Context) (<-chan Event, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/v1/events", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req) //nolint:bodyclose // closed by the reading goroutine below
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, &StatusError{Code: resp.StatusCode, Message: resp.Status}
	}
	ch := make(chan Event)
	go func() {
		defer close(ch)
		defer resp.Body.Close() //nolint:errcheck // stream ends
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var ev Event
			if json.Unmarshal([]byte(data), &ev) != nil {
				continue
			}
			select {
			case ch <- ev:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

func set(v url.Values, k, val string) {
	if val != "" {
		v.Set(k, val)
	}
}

// LooseEnds lists work Herd couldn't link to a task.
func (c *Client) LooseEnds(ctx context.Context) ([]LooseEnd, error) {
	var les []LooseEnd
	return les, c.do(ctx, http.MethodGet, "/v1/loose-ends", nil, &les)
}

// LinkLooseEnd links a loose end's work to a task.
func (c *Client) LinkLooseEnd(ctx context.Context, id, task string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/loose-ends/"+url.PathEscape(id)+"/link", LinkRequest{Task: task}, &it)
}

// DismissLooseEnd hides a loose end for good.
func (c *Client) DismissLooseEnd(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodPost, "/v1/loose-ends/"+url.PathEscape(id)+"/dismiss", nil, nil)
}

// DismissLooseEndsByRepo hides every open loose end for repo and returns
// how many were dismissed.
func (c *Client) DismissLooseEndsByRepo(ctx context.Context, repo string) (int, error) {
	var r DismissRepoReply
	return r.Dismissed, c.do(ctx, http.MethodPost, "/v1/loose-ends/dismiss-repo", DismissRepoRequest{Repo: repo}, &r)
}

// Repos lists the repos discovery found.
func (c *Client) Repos(ctx context.Context) ([]Repo, error) {
	var rs []Repo
	return rs, c.do(ctx, http.MethodGet, "/v1/repos", nil, &rs)
}

// ReviewRepos marks the discovered repos as looked over.
func (c *Client) ReviewRepos(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/repos/review", nil, nil)
}

// Capture saves a half-thought to the inbox as a note with no parent.
func (c *Client) Capture(ctx context.Context, text string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/capture", CaptureRequest{Text: text}, &it)
}

// Promote turns a captured note into a task.
func (c *Client) Promote(ctx context.Context, ref string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/promote", nil, &it)
}

// Recap returns the Friday recap.
func (c *Client) Recap(ctx context.Context, o RecapOptions) (Recap, error) {
	q := url.Values{}
	q.Set("space", o.Space)
	q.Set("by", o.By)
	q.Set("back", strconv.Itoa(o.Back))
	var r Recap
	return r, c.do(ctx, http.MethodGet, "/v1/recap?"+q.Encode(), nil, &r)
}

// Churn returns the tracking strip for a week: 0 is this week, 1 last week.
func (c *Client) Churn(ctx context.Context, back int) (Churn, error) {
	var w Churn
	return w, c.do(ctx, http.MethodGet, "/v1/churn?back="+strconv.Itoa(back), nil, &w)
}

// Graph returns the plan graph.
func (c *Client) Graph(ctx context.Context, o GraphOptions) (Graph, error) {
	q := url.Values{}
	q.Set("space", o.Space)
	q.Set("by", o.By)
	var g Graph
	return g, c.do(ctx, http.MethodGet, "/v1/graph?"+q.Encode(), nil, &g)
}

// Auto returns the "Herd noticed" card of auto-recorded tasks.
func (c *Client) Auto(ctx context.Context) (AutoCard, error) {
	var card AutoCard
	return card, c.do(ctx, http.MethodGet, "/v1/auto", nil, &card)
}

// Keep keeps an auto-recorded task.
func (c *Client) Keep(ctx context.Context, ref string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/keep", nil, &it)
}

// DismissAuto deletes an auto-recorded task; Herd won't record it again.
func (c *Client) DismissAuto(ctx context.Context, ref string) error {
	return c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/dismiss", nil, nil)
}

// File puts a captured note under a parent.
func (c *Client) File(ctx context.Context, ref, parent string) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/file", FileRequest{Parent: parent}, &it)
}

// Clear deletes a note.
func (c *Client) Clear(ctx context.Context, ref string) error {
	return c.do(ctx, http.MethodDelete, "/v1/items/"+url.PathEscape(ref), nil, nil)
}

// Nudge returns the one nudge to show now in a space ("" for all), or nil.
func (c *Client) Nudge(ctx context.Context, space string) (*Nudge, error) {
	var out NudgeReply
	return out.Nudge, c.do(ctx, http.MethodGet, "/v1/nudge?space="+url.QueryEscape(space), nil, &out)
}

// AnswerNudge answers the nudge about a task.
func (c *Client) AnswerNudge(ctx context.Context, ref string, a AnswerRequest) (Item, error) {
	var it Item
	return it, c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/answer", a, &it)
}

// Digest returns the daily digest for a space ("" for all).
func (c *Client) Digest(ctx context.Context, space string) (Digest, error) {
	var d Digest
	return d, c.do(ctx, http.MethodGet, "/v1/digest?space="+url.QueryEscape(space), nil, &d)
}

// Timeboxes lists every time box.
func (c *Client) Timeboxes(ctx context.Context) ([]Timebox, error) {
	var out []Timebox
	return out, c.do(ctx, http.MethodGet, "/v1/timeboxes", nil, &out)
}

// Timebox starts, pauses, resumes, extends or cancels a task's time box.
// A cancel returns an empty Timebox.
func (c *Client) Timebox(ctx context.Context, ref string, r TimeboxRequest) (Timebox, error) {
	var out Timebox
	path := "/v1/items/" + url.PathEscape(ref) + "/timebox"
	if r.Action == "cancel" {
		return out, c.do(ctx, http.MethodPost, path, r, nil) // nothing comes back
	}
	return out, c.do(ctx, http.MethodPost, path, r, &out)
}

// Resume returns the "pick up where I left off" view of a task.
func (c *Client) Resume(ctx context.Context, ref string) (Resume, error) {
	var out Resume
	return out, c.do(ctx, http.MethodGet, "/v1/items/"+url.PathEscape(ref)+"/resume", nil, &out)
}

// Export returns a plan in the shared item format.
func (c *Client) Export(ctx context.Context, ref string) (Export, error) {
	var out Export
	return out, c.do(ctx, http.MethodGet, "/v1/items/"+url.PathEscape(ref)+"/export", nil, &out)
}

// Send hands a plan to a target the daemon runs: file or a plugin.
func (c *Client) Send(ctx context.Context, ref string, r SendRequest) (SendReply, error) {
	var out SendReply
	return out, c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/send", r, &out)
}

// HandoffTargets names every target a plan can be sent to.
func (c *Client) HandoffTargets(ctx context.Context) ([]string, error) {
	var out []string
	return out, c.do(ctx, http.MethodGet, "/v1/handoff-targets", nil, &out)
}

// Report sends a plan or a note from a tool.
func (c *Client) Report(ctx context.Context, r ReportRequest) (ReportReply, error) {
	var out ReportReply
	return out, c.do(ctx, http.MethodPost, "/v1/report", r, &out)
}

// Mesh returns how syncing with your other machines is going.
func (c *Client) Mesh(ctx context.Context) (MeshStatus, error) {
	var st MeshStatus
	return st, c.do(ctx, http.MethodGet, "/v1/mesh", nil, &st)
}

// Conflicts lists items edited on two machines while they were apart.
func (c *Client) Conflicts(ctx context.Context) ([]Conflict, error) {
	var cs []Conflict
	return cs, c.do(ctx, http.MethodGet, "/v1/conflicts", nil, &cs)
}

// Resolve settles an item's conflict with the body you picked or merged.
func (c *Client) Resolve(ctx context.Context, ref, body string) error {
	return c.do(ctx, http.MethodPost, "/v1/items/"+url.PathEscape(ref)+"/resolve", ResolveRequest{Body: body}, nil)
}

// Drift lists repos found on more than one of your machines.
func (c *Client) Drift(ctx context.Context) ([]DriftWarning, error) {
	var ws []DriftWarning
	return ws, c.do(ctx, http.MethodGet, "/v1/drift", nil, &ws)
}

// Config reads the current machine configuration.
func (c *Client) Config(ctx context.Context) (ConfigResponse, error) {
	var out ConfigResponse
	return out, c.do(ctx, http.MethodGet, "/v1/config", nil, &out)
}

// UpdateConfig saves new machine configuration and hot-applies live settings.
func (c *Client) UpdateConfig(ctx context.Context, r UpdateConfigRequest) (ConfigResponse, error) {
	var out ConfigResponse
	return out, c.do(ctx, http.MethodPut, "/v1/config", r, &out)
}

// Projects lists all repositories known to Herd with watch, pin, and hidden flags.
func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	var out []Project
	return out, c.do(ctx, http.MethodGet, "/v1/projects", nil, &out)
}

// WatchProject adds path to watched repositories (and unhides it if hidden).
func (c *Client) WatchProject(ctx context.Context, path string) error {
	return c.do(ctx, http.MethodPost, "/v1/projects/watch", ProjectRequest{Path: path}, nil)
}

// UnwatchProject removes path from watched repositories and marks it hidden.
func (c *Client) UnwatchProject(ctx context.Context, path string) error {
	return c.do(ctx, http.MethodPost, "/v1/projects/unwatch", ProjectRequest{Path: path}, nil)
}

// UnhideProject clears a project's hidden flag so it can be seen again.
func (c *Client) UnhideProject(ctx context.Context, path string) error {
	return c.do(ctx, http.MethodPost, "/v1/projects/unhide", ProjectRequest{Path: path}, nil)
}

// PinProject pins or unpins a project folder.
func (c *Client) PinProject(ctx context.Context, path string, pinned bool) error {
	return c.do(ctx, http.MethodPost, "/v1/projects/pin", PinProjectRequest{Path: path, Pinned: pinned}, nil)
}

// Spaces lists the space registry with item and project counts.
func (c *Client) Spaces(ctx context.Context) ([]SpaceInfo, error) {
	var out []SpaceInfo
	return out, c.do(ctx, http.MethodGet, "/v1/spaces", nil, &out)
}

// CreateSpace registers a new space.
func (c *Client) CreateSpace(ctx context.Context, name string) error {
	return c.do(ctx, http.MethodPost, "/v1/spaces", SpaceRequest{Name: name}, nil)
}

// RenameSpace renames a space and cascades the change to items, project
// pins and quiet-hours rules. It reports how many items changed.
func (c *Client) RenameSpace(ctx context.Context, from, to string) (SpaceResult, error) {
	var out SpaceResult
	return out, c.do(ctx, http.MethodPost, "/v1/spaces/rename", RenameSpaceRequest{From: from, To: to}, &out)
}

// DeleteSpace removes a space and strips it from items, project pins and
// quiet-hours rules. It reports how many items changed.
func (c *Client) DeleteSpace(ctx context.Context, name string) (SpaceResult, error) {
	var out SpaceResult
	return out, c.do(ctx, http.MethodPost, "/v1/spaces/delete", DeleteSpaceRequest{Name: name}, &out)
}

// SetProjectSpace pins a project to a space (empty clears the pin) and
// replaces the spaces of items linked to it. It reports how many changed.
func (c *Client) SetProjectSpace(ctx context.Context, path, space string) (SpaceResult, error) {
	var out SpaceResult
	return out, c.do(ctx, http.MethodPost, "/v1/projects/space", ProjectSpaceRequest{Path: path, Space: space}, &out)
}

// Debug returns daemon diagnostics and recent logs.
func (c *Client) Debug(ctx context.Context) (DebugInfo, error) {
	var out DebugInfo
	return out, c.do(ctx, http.MethodGet, "/v1/debug", nil, &out)
}

// Restart asks the running daemon to restart cleanly.
func (c *Client) Restart(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/restart", nil, nil)
}

// Snapshot fetches everything the web UI shows in one request. Space and
// parked shape the board and the nudge as they do for Board and Nudge.
func (c *Client) Snapshot(ctx context.Context, space string, parked bool) (Snapshot, error) {
	q := url.Values{}
	if space != "" {
		q.Set("space", space)
	}
	if parked {
		q.Set("parked", "1")
	}
	path := "/v1/snapshot"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var out Snapshot
	return out, c.do(ctx, http.MethodGet, path, nil, &out)
}
