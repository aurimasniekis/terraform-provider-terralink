package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

func newTestClient(t *testing.T, url string) *Client {
	t.Helper()
	c, err := New(Options{
		Endpoint: url, Headers: map[string]string{"Authorization": "Bearer runtime"},
		MaxRetries: 3, Contract: protocol.Contract{Link: "foo", Version: "1.0.0", Digest: "sha256:x"},
		Sleep: func(context.Context, time.Duration) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRetriesSafeOperations(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.ResourceResponse{State: json.RawMessage(`{"id":"x"}`)})
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	if _, err := c.Resource(context.Background(), "read", "widget", protocol.OpRead, &protocol.ResourceRequest{}, false); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 3 {
		t.Fatalf("attempts = %d", n.Load())
	}
}

// A create whose outcome is ambiguous (connection dropped after the request
// was sent) must not be retried without an idempotency key.
func TestAmbiguousCreateIsNotRetried(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close() // response lost after the create was received
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	_, err := c.Resource(context.Background(), "create", "widget", protocol.OpCreate, &protocol.ResourceRequest{}, false)
	var ce *Error
	if !asError(err, &ce) || !ce.Ambiguous {
		t.Fatalf("expected ambiguous error, got %v", err)
	}
	if n.Load() != 1 {
		t.Fatalf("non-idempotent create sent %d times", n.Load())
	}

	// With an idempotency key the same failure is retried, reusing the key.
	n.Store(0)
	keys := map[string]bool{}
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys[r.Header.Get(protocol.HeaderIdempotencyKey)] = true
		if n.Add(1) == 1 {
			hj, _ := w.(http.Hijacker)
			conn, _, _ := hj.Hijack()
			conn.Close()
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.ResourceResponse{State: json.RawMessage(`{}`)})
	}))
	defer srv2.Close()
	c2 := newTestClient(t, srv2.URL)
	if _, err := c2.Resource(context.Background(), "create", "widget", protocol.OpCreate, &protocol.ResourceRequest{IdempotencyKey: "k1"}, true); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 2 || len(keys) != 1 || !keys["k1"] {
		t.Fatalf("attempts=%d keys=%v", n.Load(), keys)
	}
}

func TestCreateRetriedWhenGatewaySaysNotPerformed(t *testing.T) {
	var n atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"rate_limited","summary":"slow down"}]}`))
			return
		}
		_ = json.NewEncoder(w).Encode(protocol.ResourceResponse{State: json.RawMessage(`{}`)})
	}))
	defer srv.Close()
	if _, err := newTestClient(t, srv.URL).Resource(context.Background(), "create", "widget", protocol.OpCreate, &protocol.ResourceRequest{}, false); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 2 {
		t.Fatalf("attempts = %d", n.Load())
	}
}

func TestNoRedirectsAndNoCredentialLeak(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			leaked.Store(true)
		}
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv.URL).Handshake(context.Background())
	if err == nil || !strings.Contains(err.Error(), "never follows redirects") {
		t.Fatalf("expected redirect error, got %v", err)
	}
	if leaked.Load() {
		t.Fatal("credentials sent to redirect target")
	}
}

func TestStructuredErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(protocol.HeaderRequestID, "req-1")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"invalid_argument","summary":"Bad name","path":"/name"}]}`))
	}))
	defer srv.Close()
	_, err := newTestClient(t, srv.URL).Resource(context.Background(), "create", "widget", protocol.OpCreate, &protocol.ResourceRequest{}, false)
	var ce *Error
	if !asError(err, &ce) || ce.Code != protocol.CodeInvalidArgument || ce.RequestID != "req-1" || ce.Diagnostics[0].Path != "/name" {
		t.Fatalf("unexpected error %#v", err)
	}
}

func TestOptionsValidation(t *testing.T) {
	bad := []Options{
		{Endpoint: "http://example.com"},
		{Endpoint: "https://u:p@example.com"},
		{Endpoint: "https://example.com?token=x"},
		{Endpoint: "not a url"},
		{Endpoint: "https://example.com", Headers: map[string]string{"Content-Type": "x"}},
		{Endpoint: "https://example.com", Headers: map[string]string{"X-A": "a\r\nB: c"}},
		{Endpoint: "https://example.com", CAPEM: "nope"},
	}
	for _, o := range bad {
		if _, err := New(o); err == nil {
			t.Errorf("accepted %+v", o)
		}
	}
}

func asError(err error, target **Error) bool {
	e, ok := err.(*Error)
	if ok {
		*target = e
	}
	return ok
}

// A gateway cannot exhaust provider memory with an endless or huge body.
func TestOversizedResponseIsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"state":{"id":"`))
		chunk := []byte(strings.Repeat("a", 1<<20))
		for range MaxResponseBytes/len(chunk) + 2 {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
		_, _ = w.Write([]byte(`"}}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	_, err := c.Resource(context.Background(), "read", "widget", protocol.OpRead, &protocol.ResourceRequest{}, false)
	if err == nil || !strings.Contains(err.Error(), "large") {
		t.Fatalf("err = %v, want a size error", err)
	}
}

// The protocol allows an empty success body (for example 204 on delete).
func TestEmptySuccessBody(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNoContent} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		c := newTestClient(t, srv.URL)
		if _, err := c.Resource(context.Background(), "delete", "widget", protocol.OpDelete, &protocol.ResourceRequest{}, false); err != nil {
			t.Errorf("status %d: %v", status, err)
		}
		srv.Close()
	}
}
