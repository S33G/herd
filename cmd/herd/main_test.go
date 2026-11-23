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
