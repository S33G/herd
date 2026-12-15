package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.HasPrefix(out.String(), "herd ") {
		t.Fatalf("output = %q, want it to start with %q", out.String(), "herd ")
	}
}

func TestRunStatesListsEveryState(t *testing.T) {
	var out, errOut bytes.Buffer
	run([]string{"states"}, &out, &errOut)
	if lines := strings.Count(out.String(), "\n"); lines != 8 {
		t.Fatalf("got %d lines, want 8:\n%s", lines, out.String())
	}
}

func TestRunUnknownCommandFails(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"stampede"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "unknown command") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestHelpIsGroupedAndListsEveryCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"help"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	got := out.String()
	for _, group := range []string{
		"Board & Views",
		"Tasks & Workflow",
		"Capture & Notes",
		"Review & Activity",
		"Sync & Machines",
		"Daemon & Setup",
	} {
		if !strings.Contains(got, group) {
			t.Errorf("help lacks group %q:\n%s", group, got)
		}
	}
	for _, c := range commands {
		if !strings.Contains(got, "  "+c.name+" ") {
			t.Errorf("help lacks command %q:\n%s", c.name, got)
		}
	}
	if !strings.Contains(got, "herd help <command>") {
		t.Errorf("help lacks per-command hint:\n%s", got)
	}
}

func TestHelpForSingleCommand(t *testing.T) {
	for _, argv := range [][]string{{"help", "edit"}, {"edit", "--help"}, {"edit", "-h"}} {
		var out, errOut bytes.Buffer
		if code := run(argv, &out, &errOut); code != 0 {
			t.Fatalf("%v: exit code = %d, want 0 (stderr: %s)", argv, code, errOut.String())
		}
		got := out.String()
		for _, want := range []string{"Usage: herd edit", "--title", "--timeout", "--pin"} {
			if !strings.Contains(got, want) {
				t.Errorf("%v: output lacks %q:\n%s", argv, want, got)
			}
		}
	}
}

func TestHelpForUnknownCommandFails(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run([]string{"help", "stampede"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "unknown command") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}
