package item

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	"go.yaml.in/yaml/v3"

	"herd/internal/lifecycle"
)

// ErrNoFrontMatter means the file doesn't start with a "---" line.
var ErrNoFrontMatter = errors.New("no front matter: file must start with a --- line")

type extraField struct {
	key   string
	keyN  *yaml.Node
	value *yaml.Node
}

// comments holds the comments around one known field, so they survive
// when Herd rewrites the field.
type comments struct {
	keyHead, keyLine, keyFoot string
	valLine, valFoot          string
}

const dateLayout = "2006-01-02"

// Parse reads an item file. It fails on malformed YAML or values of the
// wrong shape, and accepts items that break the rules Validate checks.
func Parse(data []byte) (Item, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return Item{}, ErrNoFrontMatter
	}
	rest := text[3:] // starts with "\n"
	var front, body string
	switch idx := strings.Index(rest, "\n---\n"); {
	case idx >= 0:
		front, body = rest[1:idx+1], rest[idx+5:]
	case strings.HasSuffix(rest, "\n---"):
		front = rest[1 : len(rest)-3]
	default:
		return Item{}, errors.New("front matter has no closing --- line")
	}

	it := Item{Body: body}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(front), &doc); err != nil {
		return Item{}, fmt.Errorf("front matter: %w", err)
	}
	if len(doc.Content) == 0 {
		return it, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return Item{}, errors.New("front matter must be a mapping of fields")
	}
	it.docHead = joinComments(doc.HeadComment, root.HeadComment)
	it.docFoot = joinComments(root.FootComment, doc.FootComment)

	seen := map[string]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			return Item{}, fmt.Errorf("line %d: field names must be plain text", k.Line)
		}
		if seen[k.Value] {
			return Item{}, fmt.Errorf("line %d: field %q appears twice", k.Line, k.Value)
		}
		seen[k.Value] = true
		known, err := it.setField(k.Value, v)
		if err != nil {
			return Item{}, fmt.Errorf("line %d: %s: %w", v.Line, k.Value, err)
		}
		if !known {
			it.extra = append(it.extra, extraField{key: k.Value, keyN: k, value: v})
			continue
		}
		c := comments{k.HeadComment, k.LineComment, k.FootComment, v.LineComment, v.FootComment}
		if c != (comments{}) {
			if it.comments == nil {
				it.comments = map[string]comments{}
			}
			it.comments[k.Value] = c
		}
	}
	return it, nil
}

func (it *Item) setField(key string, v *yaml.Node) (known bool, err error) {
	switch key {
	case "id":
		s, err := scalar(v)
		if err != nil || s == "" {
			return true, err
		}
		it.ID, err = ulid.ParseStrict(s)
		return true, err
	case "type":
		s, err := scalar(v)
		it.Type = Type(s)
		return true, err
	case "title":
		it.Title, err = scalar(v)
	case "state":
		s, err := scalar(v)
		it.State = lifecycle.State(s)
		return true, err
	case "spaces":
		it.Spaces, err = scalarList(v)
	case "parent":
		it.Parent, err = scalar(v)
	case "links":
		it.Links, err = scalarMap(v)
	case "origin":
		s, err := scalar(v)
		it.Origin = Origin(s)
		return true, err
	case "author":
		it.Author, err = scalar(v)
	case "created":
		it.Created, err = timeField(v, time.RFC3339Nano)
	case "updated":
		it.Updated, err = timeField(v, time.RFC3339Nano)
	case "breadcrumb":
		it.Breadcrumb, err = scalar(v)
	case "doing_timeout":
		it.DoingTimeout, err = durationField(v)
	case "timebox":
		it.Timebox, err = durationField(v)
	case "park_until":
		it.ParkUntil, err = timeField(v, dateLayout)
	case "drop_reason":
		it.DropReason, err = scalar(v)
	case "tags":
		it.Tags, err = scalarList(v)
	case "private":
		it.Private, err = boolField(v)
	case "plan_source":
		it.PlanSource, err = scalar(v)
	case "pinned":
		it.Pinned, err = boolField(v)
	default:
		return false, nil
	}
	return true, err
}

// Marshal writes an item file: front matter in a fixed field order, then
// unknown fields in their original order, then the body.
func Marshal(it Item) ([]byte, error) {
	root := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, v *yaml.Node) {
		k := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
		if c, ok := it.comments[key]; ok {
			k.HeadComment, k.LineComment, k.FootComment = c.keyHead, c.keyLine, c.keyFoot
			v.LineComment, v.FootComment = c.valLine, c.valFoot
		}
		root.Content = append(root.Content, k, v)
	}
	str := func(key, s string) {
		if s != "" {
			add(key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s})
		}
	}
	list := func(key string, xs []string) {
		if len(xs) == 0 {
			return
		}
		seq := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
		for _, x := range xs {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: x})
		}
		add(key, seq)
	}
	stamp := func(key string, t time.Time, layout string) {
		if !t.IsZero() {
			add(key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!timestamp", Value: t.Format(layout)})
		}
	}
	dur := func(key string, d Duration) {
		if d > 0 {
			str(key, d.String())
		}
	}
	flag := func(key string, b bool) {
		if b {
			add(key, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
		}
	}

	if it.ID != (ulid.ULID{}) {
		str("id", it.ID.String())
	}
	str("type", string(it.Type))
	str("title", it.Title)
	str("state", string(it.State))
	list("spaces", it.Spaces)
	str("parent", it.Parent)
	if len(it.Links) > 0 {
		m := &yaml.Node{Kind: yaml.MappingNode}
		for _, k := range linkOrder(it.Links) {
			m.Content = append(m.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: it.Links[k]})
		}
		add("links", m)
	}
	str("origin", string(it.Origin))
	str("author", it.Author)
	stamp("created", it.Created, time.RFC3339Nano)
	stamp("updated", it.Updated, time.RFC3339Nano)
	str("breadcrumb", it.Breadcrumb)
	dur("doing_timeout", it.DoingTimeout)
	dur("timebox", it.Timebox)
	stamp("park_until", it.ParkUntil, dateLayout)
	str("drop_reason", it.DropReason)
	list("tags", it.Tags)
	flag("private", it.Private)
	str("plan_source", it.PlanSource)
	flag("pinned", it.Pinned)
	for _, f := range it.extra {
		root.Content = append(root.Content, f.keyN, f.value)
	}

	var buf bytes.Buffer
	buf.WriteString("---\n")
	if len(root.Content) > 0 {
		root.HeadComment = it.docHead
		root.FootComment = it.docFoot
		enc := yaml.NewEncoder(&buf)
		enc.SetIndent(2)
		if err := enc.Encode(&yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{root}}); err != nil {
			return nil, fmt.Errorf("encode front matter: %w", err)
		}
		if err := enc.Close(); err != nil {
			return nil, fmt.Errorf("encode front matter: %w", err)
		}
	}
	buf.WriteString("---\n")
	buf.WriteString(it.Body)
	return buf.Bytes(), nil
}

var preferredLinks = []string{"repo", "branch", "worktree"}

func linkOrder(m map[string]string) []string {
	var keys, others []string
	for _, k := range preferredLinks {
		if _, ok := m[k]; ok {
			keys = append(keys, k)
		}
	}
	for k := range m {
		if !slices.Contains(preferredLinks, k) {
			others = append(others, k)
		}
	}
	sort.Strings(others)
	return append(keys, others...)
}

func joinComments(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "\n" + b
	}
}

func isNull(v *yaml.Node) bool {
	return v.Kind == yaml.ScalarNode && v.ShortTag() == "!!null"
}

func scalar(v *yaml.Node) (string, error) {
	if isNull(v) {
		return "", nil
	}
	if v.Kind != yaml.ScalarNode {
		return "", errors.New("want a single value")
	}
	return v.Value, nil
}

func scalarList(v *yaml.Node) ([]string, error) {
	if isNull(v) {
		return nil, nil
	}
	if v.Kind != yaml.SequenceNode {
		return nil, errors.New("want a list, like [a, b]")
	}
	out := make([]string, 0, len(v.Content))
	for _, c := range v.Content {
		s, err := scalar(c)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func scalarMap(v *yaml.Node) (map[string]string, error) {
	if isNull(v) {
		return nil, nil
	}
	if v.Kind != yaml.MappingNode {
		return nil, errors.New("want a mapping of names to values")
	}
	out := map[string]string{}
	for i := 0; i+1 < len(v.Content); i += 2 {
		k, err := scalar(v.Content[i])
		if err != nil {
			return nil, err
		}
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("%q appears twice", k)
		}
		if out[k], err = scalar(v.Content[i+1]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func timeField(v *yaml.Node, layout string) (time.Time, error) {
	s, err := scalar(v)
	if err != nil || s == "" {
		return time.Time{}, err
	}
	return time.Parse(layout, s)
}

func durationField(v *yaml.Node) (Duration, error) {
	s, err := scalar(v)
	if err != nil || s == "" {
		return 0, err
	}
	return ParseDuration(s)
}

func boolField(v *yaml.Node) (bool, error) {
	if isNull(v) {
		return false, nil
	}
	if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!bool" {
		return false, errors.New("want true or false")
	}
	var b bool
	err := v.Decode(&b)
	return b, err
}
