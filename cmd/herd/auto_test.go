package main

import (
	"bytes"
	"strings"
	"testing"

	"herd/internal/api"
)

func TestPrintAuto(t *testing.T) {
	var b bytes.Buffer
	printAuto(&b, api.AutoCard{})
	if got := b.String(); got != "Herd hasn't noticed anything new.\n" {
		t.Fatalf("empty = %q", got)
	}
	b.Reset()
	printAuto(&b, api.AutoCard{Summary: "Herd noticed 2 things", Items: []api.Item{
		{ShortID: "7f3k", Title: "Ops api", State: "moving", Links: map[string]string{"repo": "/code/r", "branch": "feat/ops-api"}},
		{ShortID: "9a2b", Title: "Set up gantry", State: "captured", Links: map[string]string{"repo": "/code/gantry"}},
	}})
	want := "Herd noticed 2 things\n" +
		"  7f3k  Ops api  (moving)  /code/r feat/ops-api\n" +
		"  9a2b  Set up gantry  (captured)  /code/gantry\n" +
		"Keep one with `herd auto keep <ref>`, or `herd auto dismiss <ref>` and Herd won't record it again.\n"
	if got := b.String(); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestAutoCommand(t *testing.T) {
	home := withDaemonAt(t, shortHome(t))
	out, errOut, code := herd(t, home, "auto")
	if code != 0 || !strings.Contains(out, "hasn't noticed") {
		t.Fatalf("auto: %d %q %q", code, out, errOut)
	}
	out, _, _ = herd(t, home, "add", "Mine")
	ref := strings.Fields(out)[0]
	if _, errOut, code := herd(t, home, "auto", "dismiss", ref); code != 1 || !strings.Contains(errOut, "not an auto-recorded task") {
		t.Fatalf("dismiss a manual task: %d %q", code, errOut)
	}
	if _, _, code := herd(t, home, "auto", "keep"); code != 2 {
		t.Fatalf("keep with no ref: %d", code)
	}
}
