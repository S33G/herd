package api_test

import (
	"errors"
	"net/http"
	"testing"

	"herd/internal/api"
)

func TestGraphOverTheAPI(t *testing.T) {
	c := newClient(t)
	ctx := t.Context()
	if _, err := c.Add(ctx, api.AddRequest{Title: "Ops API", Spaces: []string{"work"}}); err != nil {
		t.Fatal(err)
	}
	g, err := c.Graph(ctx, api.GraphOptions{Space: "work", By: "people"})
	if err != nil || len(g.Plans) != 1 || g.Plans[0].CreatedBy != "you" || len(g.Repos) != 1 {
		t.Fatalf("graph = %+v, %v", g, err)
	}
	if g, _ := c.Graph(ctx, api.GraphOptions{By: "tools"}); len(g.Plans) != 0 {
		t.Fatalf("tools graph = %+v", g)
	}
	var se *api.StatusError
	if _, err := c.Graph(ctx, api.GraphOptions{By: "robots"}); !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("bad filter = %v", err)
	}
}
