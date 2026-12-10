package gateway_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/internal/testlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

func frozen(t *testing.T, version string, s *testlink.Store) *link.Frozen {
	t.Helper()
	f, err := testlink.New(version, s).Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func do(t *testing.T, h http.Handler, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, r)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	res := rec.Result()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

func TestDiscoveryAndSchemaEndpoints(t *testing.T) {
	f := frozen(t, "1.0.0", testlink.NewStore())
	g := gateway.MustNew([]*link.Frozen{f})

	res, body := do(t, g, http.MethodGet, "/.well-known/terralink", nil)
	if res.StatusCode != 200 || !strings.Contains(string(body), f.Digest()) {
		t.Fatalf("discovery: %d %s", res.StatusCode, body)
	}
	res, body = do(t, g, http.MethodGet, "/terralink/v1/links/foo/schema", nil)
	if res.StatusCode != 200 || !bytes.Equal(body, f.Pretty()) || res.Header.Get(protocol.HeaderContract) != f.Digest() {
		t.Fatalf("schema endpoint does not serve the exported bytes: %d", res.StatusCode)
	}
	res, _ = do(t, g, http.MethodGet, "/terralink/v1/links/foo/schemas/"+f.Digest(), nil)
	if res.StatusCode != 200 {
		t.Fatalf("schema by digest: %d", res.StatusCode)
	}
	res, _ = do(t, g, http.MethodGet, "/terralink/v1/links/foo/schemas/sha256:nope", nil)
	if res.StatusCode != 404 {
		t.Fatalf("unknown digest: %d", res.StatusCode)
	}

	g2 := gateway.MustNew([]*link.Frozen{f}, gateway.WithSchemaEndpoints(false))
	if res, _ := do(t, g2, http.MethodGet, "/terralink/v1/links/foo/schema", nil); res.StatusCode != 404 {
		t.Fatalf("disabled schema endpoint: %d", res.StatusCode)
	}
}

func TestResourceLifecycleOverHTTP(t *testing.T) {
	f := frozen(t, "1.0.0", testlink.NewStore())
	g := gateway.MustNew([]*link.Frozen{f}, gateway.WithPathPrefix("/api"))
	req := protocol.ResourceRequest{
		Protocol: "1", Contract: f.Contract(), RequestID: "r1",
		Config:       json.RawMessage(`{"name":"a","region":"eu","size":null}`),
		Planned:      json.RawMessage(`{"name":"a","region":"eu","size":1,"id":null}`),
		UnknownPaths: []string{"/id"},
	}
	res, body := do(t, g, http.MethodPost, "/api/terralink/v1/links/foo/resources/widget/create", req)
	if res.StatusCode != 200 || res.Header.Get(protocol.HeaderRequestID) == "" {
		t.Fatalf("create: %d %s", res.StatusCode, body)
	}
	var out protocol.ResourceResponse
	_ = json.Unmarshal(body, &out)
	if !strings.Contains(string(out.State), `"id":"w-1"`) {
		t.Fatalf("state: %s", out.State)
	}

	read := protocol.ResourceRequest{Protocol: "1", Contract: f.Contract(), Prior: json.RawMessage(`{"id":"missing"}`)}
	res, body = do(t, g, http.MethodPost, "/api/terralink/v1/links/foo/resources/widget/read", read)
	if res.StatusCode != 404 || !strings.Contains(string(body), protocol.CodeNotFound) {
		t.Fatalf("read missing: %d %s", res.StatusCode, body)
	}
}

func TestIncompatibleContractAndMultipleVersions(t *testing.T) {
	s := testlink.NewStore()
	v1, v2 := frozen(t, "1.0.0", s), frozen(t, "1.1.0", s)
	if v1.Digest() == v2.Digest() {
		t.Fatal("versions should differ")
	}
	g := gateway.MustNew([]*link.Frozen{v1, v2})
	for _, f := range []*link.Frozen{v1, v2} {
		res, body := do(t, g, http.MethodPost, "/terralink/v1/links/foo/handshake", protocol.HandshakeRequest{Protocol: "1", Contract: f.Contract()})
		if res.StatusCode != 200 || !strings.Contains(string(body), f.Digest()) {
			t.Fatalf("handshake %s: %d %s", f.Version(), res.StatusCode, body)
		}
	}
	bad := protocol.Contract{Link: "foo", Version: "0.9.0", Digest: "sha256:abc"}
	res, body := do(t, g, http.MethodPost, "/terralink/v1/links/foo/handshake", protocol.HandshakeRequest{Protocol: "1", Contract: bad})
	if res.StatusCode != 409 || !strings.Contains(string(body), protocol.CodeIncompatibleContract) || !strings.Contains(string(body), "1.1.0") {
		t.Fatalf("incompatible handshake: %d %s", res.StatusCode, body)
	}
	res, _ = do(t, g, http.MethodPost, "/terralink/v1/links/foo/handshake", protocol.HandshakeRequest{Protocol: "2", Contract: v1.Contract()})
	if res.StatusCode != 409 {
		t.Fatalf("unsupported protocol: %d", res.StatusCode)
	}
	if _, err := gateway.New([]*link.Frozen{v1, v1}); err == nil {
		t.Fatal("duplicate contract accepted")
	}
}

type panicky struct{ *testlink.Store }

func (panicky) Read(context.Context, *link.ReadRequest) (*link.ReadResponse, error) { panic("boom") }

func TestPanicsAndInternalErrorsDoNotLeak(t *testing.T) {
	s := testlink.NewStore()
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})
	_ = l.Resource("widget", testlink.WidgetSchema(), panicky{s})
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	g := gateway.MustNew([]*link.Frozen{f})
	res, body := do(t, g, http.MethodPost, "/terralink/v1/links/foo/resources/widget/read",
		protocol.ResourceRequest{Protocol: "1", Contract: f.Contract(), Prior: json.RawMessage(`{"id":"x"}`)})
	if res.StatusCode != 500 || strings.Contains(string(body), "boom") {
		t.Fatalf("panic response: %d %s", res.StatusCode, body)
	}
}

func TestMalformedRequests(t *testing.T) {
	f := frozen(t, "1.0.0", testlink.NewStore())
	g := gateway.MustNew([]*link.Frozen{f}, gateway.WithMaxBodyBytes(64))
	cases := []struct {
		method, path string
		body         string
		status       int
	}{
		{"POST", "/terralink/v1/links/foo/resources/widget/create", `{`, 400},
		{"POST", "/terralink/v1/links/foo/resources/widget/create", `{"unknown_field":1}`, 400},
		{"POST", "/terralink/v1/links/foo/resources/widget/create", strings.Repeat(" ", 100), 413},
		{"GET", "/terralink/v1/links/foo/resources/widget/create", ``, 405},
		{"POST", "/terralink/v1/links/bar/handshake", `{}`, 404},
		{"GET", "/elsewhere", ``, 404},
	}
	for _, c := range cases {
		req := httptest.NewRequest(c.method, c.path, strings.NewReader(c.body))
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Errorf("%s %s %q: status %d, want %d (%s)", c.method, c.path, c.body, rec.Code, c.status, rec.Body)
		}
	}
}

// Request bodies are decoded strictly: exact field names (encoding/json alone
// matches them case-insensitively), no trailing data, and a contract for the
// Link named in the path.
func TestStrictDecodingAndLinkCheck(t *testing.T) {
	f := frozen(t, "1.0.0", testlink.NewStore())
	g := gateway.MustNew([]*link.Frozen{f})
	contract := `{"link":"foo","version":"1.0.0","digest":"` + f.Digest() + `"}`
	cases := []struct {
		name, body string
		status     int
	}{
		{"valid", `{"protocol":"` + protocol.Version + `","contract":` + contract + `}`, 200},
		{"valid with capabilities", `{"protocol":"` + protocol.Version + `","contract":` + contract + `,"capabilities":["x"]}`, 200},
		{"field name case", `{"PROTOCOL":"` + protocol.Version + `","contract":` + contract + `}`, 400},
		{"nested field name case", `{"protocol":"` + protocol.Version + `","contract":{"Link":"foo","version":"1.0.0","digest":"` + f.Digest() + `"}}`, 400},
		{"trailing data", `{"protocol":"` + protocol.Version + `","contract":` + contract + `} {}`, 400},
		{"another Link's contract", `{"protocol":"` + protocol.Version + `","contract":{"link":"bar","version":"1.0.0","digest":"` + f.Digest() + `"}}`, 409},
	}
	for _, c := range cases {
		req := httptest.NewRequest("POST", "/terralink/v1/links/foo/handshake", strings.NewReader(c.body))
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		if rec.Code != c.status {
			t.Errorf("%s: status %d, want %d (%s)", c.name, rec.Code, c.status, rec.Body)
		}
	}
}
