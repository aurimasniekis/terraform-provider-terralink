package observe_test

import (
	"context"
	"expvar"
	"fmt"
	"net/http/httptest"
	"strings"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/internal/testlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/observe"
)

// Count requests by Link, type, operation and outcome. The same hook can
// feed Prometheus counters and histograms (ev.Duration) or OpenTelemetry
// metrics; the SDK depends on none of them.
func ExampleFunc() {
	requests := expvar.NewMap("terralink_requests")
	obs := observe.Func(func(_ context.Context, ev observe.Event) {
		outcome := "ok"
		if ev.Code != "" {
			outcome = ev.Code
		}
		requests.Add(strings.Join([]string{ev.Link, ev.Type, ev.Op, outcome}, "/"), 1)
	})

	frozen, _ := testlink.New("1.0.0", testlink.NewStore()).Freeze()
	g := gateway.MustNew([]*link.Frozen{frozen}, gateway.WithObserver(obs))

	// A request for an unknown Link and one for a malformed handshake.
	for _, path := range []string{"/terralink/v1/links/nope/handshake", "/terralink/v1/links/foo/handshake"} {
		g.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", path, strings.NewReader("{")))
	}
	requests.Do(func(kv expvar.KeyValue) { fmt.Println(kv.Key, kv.Value) })
	// Output:
	// foo//handshake/invalid_argument 1
	// nope///unsupported 1
}
