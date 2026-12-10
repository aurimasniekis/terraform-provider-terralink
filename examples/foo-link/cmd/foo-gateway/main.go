// Command foo-gateway serves Foo Link over the TerraLink protocol.
//
// It demonstrates that authentication belongs to the service, not to
// TerraLink: the gateway wraps the SDK handler in its own middleware with
// separate credentials for schema retrieval and for runtime operations.
//
//	FOO_API_TOKEN     required bearer token for lifecycle operations
//	FOO_SCHEMA_TOKEN  optional bearer token for schema endpoints (public if unset)
//
// Reference implementation only: in-memory storage, static tokens.
package main

import (
	"crypto/subtle"
	"flag"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()

	apiToken := os.Getenv("FOO_API_TOKEN")
	if apiToken == "" {
		log.Fatal("FOO_API_TOKEN must be set")
	}
	schemaToken := os.Getenv("FOO_SCHEMA_TOKEN")

	frozen, err := foolink.New(foolink.NewStore())
	if err != nil {
		log.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	g, err := gateway.New([]*link.Frozen{frozen}, gateway.WithLogger(logger))
	if err != nil {
		log.Fatal(err)
	}
	logger.Info("serving Foo Link", "addr", *addr, "version", frozen.Version(), "digest", frozen.Digest())

	srv := &http.Server{
		Addr:              *addr,
		Handler:           auth(g, apiToken, schemaToken),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}

// auth is the service's own middleware: schema endpoints and discovery use
// the schema token (or are public), everything else needs the API token.
func auth(next http.Handler, apiToken, schemaToken string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		want := apiToken
		if r.Method == http.MethodGet && (strings.HasSuffix(r.URL.Path, "/schema") || strings.Contains(r.URL.Path, "/schemas/") || r.URL.Path == "/.well-known/terralink") {
			want = schemaToken
		}
		if want != "" && !bearerMatches(r, want) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"unauthenticated","summary":"Missing or invalid bearer token"}]}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerMatches(r *http.Request, want string) bool {
	got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return ok && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
