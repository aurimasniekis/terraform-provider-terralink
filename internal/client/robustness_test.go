package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

func TestRetryAfterIsHonouredAndCapped(t *testing.T) {
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{{"7", 7 * time.Second}, {"3600", 60 * time.Second}} {
		var n atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if n.Add(1) == 1 {
				w.Header().Set("Retry-After", tc.header)
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write([]byte(`{"state":{"id":"x"}}`))
		}))
		var slept []time.Duration
		c, err := New(Options{Endpoint: srv.URL, MaxRetries: 2, Contract: protocol.Contract{Link: "foo", Version: "1", Digest: "sha256:x"},
			Sleep: func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Resource(context.Background(), "read", "widget", protocol.OpRead, &protocol.ResourceRequest{}, false); err != nil {
			t.Fatal(err)
		}
		srv.Close()
		if len(slept) != 1 || slept[0] != tc.want {
			t.Errorf("Retry-After %s: slept %v, want [%v]", tc.header, slept, tc.want)
		}
	}
}

// Cancelling (Ctrl-C in Terraform) stops an in-flight request promptly and
// is not retried.
func TestCancellationStopsInFlightRequest(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		// Reading the body lets net/http notice the client going away.
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()
	c, err := New(Options{Endpoint: srv.URL, MaxRetries: 3, Contract: protocol.Contract{Link: "foo", Version: "1", Digest: "sha256:x"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	_, err = c.Resource(ctx, "read", "widget", protocol.OpRead, &protocol.ResourceRequest{}, false)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("cancellation took %v", d)
	}
	if n.Load() != 1 {
		t.Fatalf("cancelled request was retried (%d attempts)", n.Load())
	}
}

// Cancelling during a long Retry-After backoff returns immediately.
func TestCancellationDuringBackoff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c, err := New(Options{Endpoint: srv.URL, MaxRetries: 3, Contract: protocol.Contract{Link: "foo", Version: "1", Digest: "sha256:x"}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	_, err = c.Resource(ctx, "read", "widget", protocol.OpRead, &protocol.ResourceRequest{}, false)
	if err == nil {
		t.Fatal("expected an error")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("cancellation during backoff took %v", d)
	}
}
