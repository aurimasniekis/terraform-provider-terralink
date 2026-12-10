package source

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/defs"
)

func TestIsPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700:4700::1111": true,
		"127.0.0.1": false, "::1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.1.1": false,
		"169.254.169.254": false, "fe80::1": false, "100.64.0.1": false, "0.0.0.0": false, "::": false,
		"::ffff:169.254.169.254": false, "fd00::1": false,
	} {
		if got := isPublic(netip.MustParseAddr(addr)); got != want {
			t.Errorf("isPublic(%s) = %v, want %v", addr, got, want)
		}
	}
}

// listen6 starts a server on [::1], which the tests treat as private while
// 127.0.0.1 stands in for a public address.
func listen6(t *testing.T, h http.Handler) string {
	t.Helper()
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback:", err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.Listener = ln
	srv.Start()
	t.Cleanup(srv.Close)
	return srv.URL
}

func fetch(t *testing.T, raw string) error {
	t.Helper()
	u, _ := url.Parse(raw)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Default{}.Fetch(ctx, &defs.Link{ID: "foo", Kind: defs.SourceURL, URL: u, Timeout: 5 * time.Second})
	return err
}

func TestRedirectFromPublicToPrivateIsRefused(t *testing.T) {
	orig := isPublic
	t.Cleanup(func() { isPublic = orig })
	isPublic = func(a netip.Addr) bool { return a == netip.MustParseAddr("127.0.0.1") || orig(a) }

	var internalHits int
	internal := listen6(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		internalHits++
		_, _ = w.Write([]byte(`{}`))
	}))
	public := httptest.NewServer(http.RedirectHandler(internal+"/latest/meta-data", http.StatusFound))
	t.Cleanup(public.Close)

	err := fetch(t, public.URL+"/foo.json")
	if err == nil || !strings.Contains(err.Error(), "non-public address") {
		t.Fatalf("err = %v, want refusal", err)
	}
	if internalHits != 0 {
		t.Fatal("the private address was contacted")
	}
}

// Sources users configure on internal addresses keep working, including
// redirects within the internal network.
func TestInternalSourcesMayRedirectInternally(t *testing.T) {
	target := listen6(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not a schema"))
	}))
	origin := httptest.NewServer(http.RedirectHandler(target+"/foo.json", http.StatusFound))
	t.Cleanup(origin.Close)
	err := fetch(t, origin.URL+"/foo.json")
	if err != nil && strings.Contains(err.Error(), "non-public") {
		t.Fatalf("internal redirect refused: %v", err)
	}
}
