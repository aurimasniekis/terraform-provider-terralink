package main

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

func TestValidate(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"validate", "../../examples/foo-link/schemas/foo.schema.json"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "ok: foo") || !strings.Contains(out.String(), "sha256:") {
		t.Fatalf("unexpected output %q", out.String())
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	_ = os.WriteFile(bad, []byte(`{"format":"terralink.schema/v1","link":{"id":"Bad"}}`), 0o600)
	out.Reset()
	errOut.Reset()
	if code := run(context.Background(), []string{"validate", bad}, &out, &errOut); code != 1 || errOut.Len() == 0 {
		t.Fatalf("invalid definition: exit %d, stderr %q", code, errOut.String())
	}
}

func TestConformanceCommand(t *testing.T) {
	frozen, _ := foolink.New(foolink.NewStore())
	g := gateway.MustNew([]*link.Frozen{frozen})
	srv := httptest.NewServer(g)
	defer srv.Close()
	fx := filepath.Join(t.TempDir(), "fixtures.json")
	_ = os.WriteFile(fx, []byte(`{"resources":{"widget":{"create":{"name":"a","region":"eu-west"}}},"data_sources":{"widget":{"config":{"id":"${widget.id}"}}}}`), 0o600)
	t.Setenv("CONFORMANCE_TOKEN", "secret")
	var out, errOut bytes.Buffer
	code := run(context.Background(), []string{"conformance", "--endpoint", srv.URL, "--link", "foo", "--fixtures", fx, "-H", "Authorization: Bearer ${CONFORMANCE_TOKEN}"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out.String(), errOut.String())
	}
	if strings.Contains(out.String(), "secret") {
		t.Fatal("output leaks a header value")
	}
	if !strings.Contains(out.String(), "0 failed") {
		t.Fatalf("unexpected report:\n%s", out.String())
	}
}
