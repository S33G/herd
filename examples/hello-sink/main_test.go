package main

import (
	"io"
	"testing"

	"herd/internal/contract"
	"herd/internal/contract/contracttest"
)

func TestHelloPassesTheSinkKit(t *testing.T) {
	contracttest.Sink(t, func(t *testing.T) contract.Sink { return hello{out: io.Discard} })
}
