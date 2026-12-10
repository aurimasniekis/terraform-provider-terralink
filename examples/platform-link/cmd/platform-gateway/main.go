// Command platform-gateway serves Platform Link and Foo Link from one
// gateway, mounted under /terraform inside a larger HTTP application, with
// API-key authentication implemented by the service itself.
//
//	PLATFORM_API_KEY  required key, sent by Terraform as X-Api-Key
//
// Reference implementation only: in-memory storage, a static key.
package main

import (
	"crypto/subtle"
	"flag"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/examples/platform-link/platformlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8190", "listen address")
	flag.Parse()
	key := os.Getenv("PLATFORM_API_KEY")
	if key == "" {
		log.Fatal("PLATFORM_API_KEY must be set")
	}

	platform, err := platformlink.New(platformlink.NewStore())
	if err != nil {
		log.Fatal(err)
	}
	foo, err := foolink.New(foolink.NewStore())
	if err != nil {
		log.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	g := gateway.MustNew([]*link.Frozen{platform, foo},
		gateway.WithPathPrefix("/terraform"),
		gateway.WithLogger(logger))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.Handle("/terraform/", apiKey(g, key))

	logger.Info("serving", "addr", *addr, "platform", platform.Digest(), "foo", foo.Digest())
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func apiKey(next http.Handler, key string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Api-Key")), []byte(key)) != 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"unauthenticated","summary":"Missing or invalid X-Api-Key"}]}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
