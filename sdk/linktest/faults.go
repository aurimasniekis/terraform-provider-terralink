package linktest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"time"
)

// FaultKind selects what a Fault does to a matching request.
type FaultKind int

const (
	// DropResponse lets the gateway process the request, then closes the
	// connection without a response: the client cannot tell whether the
	// operation happened (an "ambiguous" failure).
	DropResponse FaultKind = iota
	// DropRequest closes the connection before the gateway sees the
	// request: the operation provably did not happen.
	DropRequest
	// Unavailable answers 503 with the unavailable error code and the
	// configured Retry-After, without calling the gateway.
	Unavailable
	// RateLimited answers 429 with the rate_limited error code.
	RateLimited
	// Delay waits before passing the request to the gateway.
	Delay
)

// Fault describes one injected failure.
type Fault struct {
	// Op matches the last path segment, for example "create", "read",
	// "poll", "handshake" or "schema". Empty matches every request.
	Op string
	// Type, if set, matches the resource or data source type segment.
	Type string
	Kind FaultKind
	// Times limits how many matching requests are affected (0 = all).
	Times int
	// RetryAfter is sent with Unavailable and RateLimited.
	RetryAfter time.Duration
	// Wait is the delay for Delay.
	Wait time.Duration
}

// Faults is HTTP middleware that injects failures in front of a gateway,
// for testing retry, idempotency and recovery behaviour of Links and of
// the provider. It is safe for concurrent use.
type Faults struct {
	next   http.Handler
	mu     sync.Mutex
	faults []*faultState
	hits   map[string]int
}

type faultState struct {
	Fault
	used int
}

// NewFaults wraps next with the given faults, applied in order.
func NewFaults(next http.Handler, faults ...Fault) *Faults {
	f := &Faults{next: next, hits: map[string]int{}}
	for _, ft := range faults {
		f.faults = append(f.faults, &faultState{Fault: ft})
	}
	return f
}

// Hits returns how many requests reached the middleware for an op (last
// path segment), including faulted ones.
func (f *Faults) Hits(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[op]
}

func (f *Faults) match(r *http.Request) *faultState {
	segs := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	op := segs[len(segs)-1]
	typ := ""
	if len(segs) >= 2 {
		typ = segs[len(segs)-2]
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits[op]++
	for _, ft := range f.faults {
		if (ft.Op == "" || ft.Op == op) && (ft.Type == "" || ft.Type == typ) && (ft.Times == 0 || ft.used < ft.Times) {
			ft.used++
			return ft
		}
	}
	return nil
}

func (f *Faults) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ft := f.match(r)
	if ft == nil {
		f.next.ServeHTTP(w, r)
		return
	}
	switch ft.Kind {
	case DropRequest:
		hijackClose(w)
	case DropResponse:
		f.next.ServeHTTP(httptest.NewRecorder(), r)
		hijackClose(w)
	case Unavailable, RateLimited:
		status, code := http.StatusServiceUnavailable, "unavailable"
		if ft.Kind == RateLimited {
			status, code = http.StatusTooManyRequests, "rate_limited"
		}
		secs := int((ft.RetryAfter + time.Second - 1) / time.Second)
		if secs > 0 {
			w.Header().Set("Retry-After", fmt.Sprint(secs))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"diagnostics":[{"severity":"error","code":%q,"summary":"injected fault"}]}`, code)
	case Delay:
		select {
		case <-time.After(ft.Wait):
		case <-r.Context().Done():
			return
		}
		f.next.ServeHTTP(w, r)
	}
}

func hijackClose(w http.ResponseWriter) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		panic("linktest: fault injection needs a hijackable connection (use net/http or httptest servers)")
	}
	conn, _, err := hj.Hijack()
	if err == nil {
		_ = conn.Close()
	}
}
