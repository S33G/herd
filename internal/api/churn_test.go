package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"herd/internal/api"
	"herd/internal/clock"
	"herd/internal/core"
)

func TestChurnOverTheAPI(t *testing.T) {
	var se *api.StatusError
	if _, err := newClient(t).Churn(t.Context(), 0); !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Fatalf("churn with the module off = %v", err)
	}

	srv := httptest.NewServer(api.NewServer(newCoreWith(t, func(o *core.Options) { o.Churn = true }), clock.NewFake(time.Time{}), "test"))
	t.Cleanup(srv.Close)
	c := api.NewClient(srv.URL, srv.Client())
	w, err := c.Churn(t.Context(), 1)
	if err != nil || len(w.Days) != 7 || !w.Approximate {
		t.Fatalf("churn = %+v, %v", w, err)
	}
	if _, err := c.Churn(t.Context(), -1); !errors.As(err, &se) || se.Code != http.StatusBadRequest {
		t.Fatalf("negative weeks back = %v", err)
	}
}
