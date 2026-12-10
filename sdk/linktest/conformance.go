package linktest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// Conformance serves h (a gateway, possibly wrapped in your middleware or
// mounted in your framework) on a test server and runs the protocol
// conformance suite against it for frozen. mount is the path the gateway is
// mounted under ("" for the root). Every failed check fails t.
func Conformance(t testing.TB, h http.Handler, mount string, frozen *link.Frozen, fixtures conformance.Fixtures, headers map[string]string) *conformance.Report {
	t.Helper()
	doc, err := schema.Parse(frozen.Pretty())
	if err != nil {
		t.Fatalf("linktest: %v", err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	rep, err := conformance.Run(context.Background(), conformance.Config{
		Endpoint: srv.URL + mount, Headers: headers, Document: doc, Fixtures: fixtures,
	})
	if err != nil {
		t.Fatalf("linktest: %v", err)
	}
	for _, r := range rep.Results {
		if r.Status == conformance.Fail {
			t.Errorf("conformance: %s: %s", r.Name, r.Detail)
		}
	}
	return rep
}
