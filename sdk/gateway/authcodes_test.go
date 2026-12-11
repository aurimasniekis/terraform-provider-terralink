package gateway_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

type denyAll struct{ err error }

func (d denyAll) Create(context.Context, *link.CreateRequest) (*link.CreateResponse, error) {
	return nil, d.err
}
func (d denyAll) Read(context.Context, *link.ReadRequest) (*link.ReadResponse, error) {
	return nil, d.err
}
func (d denyAll) Update(context.Context, *link.UpdateRequest) (*link.UpdateResponse, error) {
	return nil, d.err
}
func (d denyAll) Delete(context.Context, *link.DeleteRequest) error { return d.err }

func TestAuthErrorsMapToHTTPStatus(t *testing.T) {
	for _, c := range []struct {
		err    error
		code   string
		status int
	}{
		{link.PermissionDenied("not allowed"), protocol.CodePermissionDenied, http.StatusForbidden},
		{link.Unauthenticated("bad token"), protocol.CodeUnauthenticated, http.StatusUnauthorized},
	} {
		l := link.New(link.Info{ID: "t", Name: "T", Version: "1.0.0"})
		_ = l.Resource("thing", schema.Resource{
			Identity:  schema.Identity{Attributes: []string{"n"}},
			Lifecycle: schema.Lifecycle{Update: true},
			Attributes: map[string]*schema.Attribute{
				"n": {Type: schema.TypeString, Required: true},
			},
		}, denyAll{c.err})
		f, err := l.Freeze()
		if err != nil {
			t.Fatal(err)
		}
		g := gateway.MustNew([]*link.Frozen{f})
		req := protocol.ResourceRequest{Protocol: "1", Contract: f.Contract(), Prior: json.RawMessage(`{"n":"a"}`)}
		res, body := do(t, g, http.MethodPost, "/terralink/v1/links/t/resources/thing/read", req)
		if res.StatusCode != c.status || !strings.Contains(string(body), c.code) {
			t.Errorf("%s: got %d %s, want %d", c.code, res.StatusCode, body, c.status)
		}
	}
}
