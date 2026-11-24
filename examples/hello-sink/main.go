// Command hello-sink is the smallest useful Herd plugin: a Sink that
// prints every notice to its standard error, which the daemon logs. Copy
// it to start a plugin of your own.
//
//	go build -o ~/.herd/plugins/hello-sink ./examples/hello-sink
//	herd plugins describe hello-sink
package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"herd/internal/contract"
	"herd/internal/plugin"
)

type hello struct{ out io.Writer }

func (hello) Describe() contract.Info {
	return contract.Info{
		Name: "hello-sink", Kind: contract.KindSink, Versions: []int{1},
		Description: "Prints every notice to the daemon log",
	}
}

func (h hello) Deliver(_ context.Context, n contract.Notice) (contract.Outcome, error) {
	_, err := fmt.Fprintf(h.out, "hello-sink: %s %q %s\n", n.Kind, n.Title, n.Text)
	return contract.OutcomeDelivered, err
}

func main() {
	if err := plugin.Serve(hello{out: os.Stderr}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
