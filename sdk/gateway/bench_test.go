package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/internal/testlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

// BenchmarkDispatchRead measures the gateway's own overhead for a resource
// read: routing, contract check, decoding, validation and encoding.
func BenchmarkDispatchRead(b *testing.B) {
	store := testlink.NewStore()
	f, err := testlink.New("1.0.0", store).Freeze()
	if err != nil {
		b.Fatal(err)
	}
	g := gateway.MustNew([]*link.Frozen{f})
	c := protocol.Contract{Link: "foo", Version: "1.0.0", Digest: f.Digest()}
	created, err := f.ServeResource(context.Background(), "widget", protocol.OpCreate, &protocol.ResourceRequest{
		Protocol: protocol.Version, Contract: c,
		Config:  json.RawMessage(`{"name":"a","region":"eu","size":null,"id":null}`),
		Planned: json.RawMessage(`{"name":"a","region":"eu","size":1,"id":null}`), UnknownPaths: []string{"/id"},
	})
	if err != nil {
		b.Fatal(err)
	}
	body, _ := json.Marshal(protocol.ResourceRequest{Protocol: protocol.Version, Contract: c, RequestID: "bench", Prior: created.State})
	req := gateway.Request{Method: http.MethodPost, Path: "/terralink/v1/links/foo/resources/widget/read", Header: http.Header{}, Body: body}
	b.ReportAllocs()
	for b.Loop() {
		if resp := g.Dispatch(context.Background(), req); resp.Status != http.StatusOK {
			b.Fatalf("status %d: %s", resp.Status, resp.Body)
		}
	}
}
