package e2e

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

// chaos injects random failures that a correct client must absorb: 503
// and 429 on any request (the gateway did nothing), and dropped responses
// on reads and deletes (the gateway did the work, the client cannot tell).
type chaos struct {
	next http.Handler
	rate float64

	mu       sync.Mutex
	rnd      *rand.Rand
	requests int
	injected map[string]int
}

func (c *chaos) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	op := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	c.mu.Lock()
	c.requests++
	roll, pick := c.rnd.Float64(), c.rnd.IntN(3)
	inject := r.Method == http.MethodPost && op != "handshake" && roll < c.rate
	if inject && pick == 2 && op != "read" && op != "delete" {
		pick = 0 // only reads and deletes are safe to process and then drop
	}
	if inject {
		c.injected[[]string{"unavailable", "rate_limited", "dropped_response"}[pick]]++
	}
	c.mu.Unlock()
	if !inject {
		c.next.ServeHTTP(w, r)
		return
	}
	switch pick {
	case 0:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"unavailable","summary":"chaos"}]}`))
	case 1:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"rate_limited","summary":"chaos"}]}`))
	case 2:
		c.next.ServeHTTP(&discard{header: http.Header{}}, r)
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
	}
}

type discard struct{ header http.Header }

func (d *discard) Header() http.Header         { return d.header }
func (d *discard) Write(b []byte) (int, error) { return len(b), nil }
func (d *discard) WriteHeader(int)             {}

// TestSoak repeatedly creates, updates, scales and destroys widgets through
// Terraform against a gateway with random retryable faults. It runs only
// when TERRALINK_SOAK is set to a duration, for example TERRALINK_SOAK=15m.
//
// After every cycle it checks that the service holds exactly the expected
// objects (no duplicates, nothing lost), that a fresh plan shows no
// changes, and at the end that nothing leaked in the gateway process.
func TestSoak(t *testing.T) {
	raw := os.Getenv("TERRALINK_SOAK")
	if raw == "" {
		t.Skip("set TERRALINK_SOAK to a duration (for example 15m) to run the soak test")
	}
	duration, err := time.ParseDuration(raw)
	if err != nil {
		t.Fatalf("TERRALINK_SOAK: %v", err)
	}
	store := foolink.NewStore()
	frozen, _ := foolink.New(store)
	c := &chaos{next: gateway.MustNew([]*link.Frozen{frozen}), rate: 0.05, rnd: rand.New(rand.NewPCG(1, 2)), injected: map[string]int{}}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	schemaHost := newMutableSchema(t, frozen)

	w := newWorkspace(t, map[string]string{
		"terralink.hcl": fmt.Sprintf("link \"foo\" {\n  source = %q\n}\n", schemaHost.url),
		"main.tf": `
terraform {
  required_providers {
    terralink = { source = "aurimasniekis/terralink" }
  }
}
variable "n" { type = number }
variable "generation" { type = string }
provider "terralink" {
  endpoint    = "` + srv.URL + `"
  max_retries = 5
}
resource "terralink_foo_widget" "w" {
  count  = var.n
  name   = "soak-${count.index}"
  region = "eu-west"
  tags   = { generation = var.generation }
}
`,
	})
	vars := func(n, gen int) []string {
		return []string{"TF_VAR_n=" + fmt.Sprint(n), "TF_VAR_generation=" + fmt.Sprint(gen)}
	}
	expect := func(when string, n int) {
		t.Helper()
		if got := len(store.IDs()); got != n {
			t.Fatalf("%s: service holds %d widgets, want %d", when, got, n)
		}
	}

	runtime.GC()
	baseGoroutines := runtime.NumGoroutine()
	start := time.Now()
	cycles, applies := 0, 0
	for ; time.Since(start) < duration; cycles++ {
		n := 5 + cycles%16
		w.mustRun(vars(n, cycles), "apply", "-auto-approve", "-input=false")
		applies++
		expect(fmt.Sprintf("cycle %d apply", cycles), n)
		out, err := w.run(vars(n, cycles), "plan", "-detailed-exitcode", "-input=false")
		var exit *exec.ExitError
		if err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 0) {
			t.Fatalf("cycle %d: plan after apply is not empty (%v):\n%s", cycles, err, out)
		}
		if cycles%10 == 9 {
			w.mustRun(vars(n, cycles), "destroy", "-auto-approve", "-input=false")
			expect(fmt.Sprintf("cycle %d destroy", cycles), 0)
		}
	}
	w.mustRun(vars(0, 0), "destroy", "-auto-approve", "-input=false")
	expect("final destroy", 0)

	srv.CloseClientConnections()
	var goroutines int
	for range 50 {
		runtime.GC()
		if goroutines = runtime.NumGoroutine(); goroutines <= baseGoroutines+5 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	c.mu.Lock()
	defer c.mu.Unlock()
	t.Logf("soak: %s, %d cycles, %d applies, %d gateway requests, injected faults %v, goroutines %d -> %d, gateway heap %d KiB",
		time.Since(start).Round(time.Second), cycles, applies, c.requests, c.injected, baseGoroutines, goroutines, ms.HeapAlloc>>10)
	if goroutines > baseGoroutines+5 {
		t.Errorf("goroutines grew from %d to %d", baseGoroutines, goroutines)
	}
	if c.injected["dropped_response"] == 0 || c.injected["unavailable"] == 0 || c.injected["rate_limited"] == 0 {
		t.Errorf("soak too short to exercise every fault: %v", c.injected)
	}
}
