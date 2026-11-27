package main

import (
	"strings"
	"testing"
)

func TestTUIWithoutADaemonSaysHowToStartOne(t *testing.T) {
	_, errOut, code := herd(t, shortHome(t), "tui")
	if code != 1 || !strings.Contains(errOut, "herd daemon") {
		t.Fatalf("code %d, stderr %q", code, errOut)
	}
}
