package link_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

type echo struct{}

func (echo) Create(_ context.Context, r *link.CreateRequest) (*link.CreateResponse, error) {
	return &link.CreateResponse{State: r.Planned}, nil
}
func (echo) Read(_ context.Context, r *link.ReadRequest) (*link.ReadResponse, error) {
	return &link.ReadResponse{State: r.Prior}, nil
}
func (echo) Update(_ context.Context, r *link.UpdateRequest) (*link.UpdateResponse, error) {
	return &link.UpdateResponse{State: r.Planned}, nil
}
func (echo) Delete(context.Context, *link.DeleteRequest) error { return nil }

func TestMistypedInputIsInvalidArgument(t *testing.T) {
	l := link.New(link.Info{ID: "t", Name: "T", Version: "1.0.0"})
	_ = l.Resource("thing", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"n"}},
		Lifecycle: schema.Lifecycle{Update: true},
		Attributes: map[string]*schema.Attribute{
			"n":    {Type: schema.TypeString, Required: true},
			"cpu":  {Type: schema.TypeNumber, Optional: true},
			"tags": {Type: schema.TypeList, Element: &schema.TypeSpec{Type: schema.TypeString}, Optional: true},
		},
	}, echo{})
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	c := protocol.Contract{Link: "t", Version: "1.0.0", Digest: f.Digest()}
	cases := map[string]string{
		"string for number":  `{"n":"a","cpu":"1.5","tags":null}`,
		"unknown attribute":  `{"n":"a","cpu":null,"tags":null,"x":1}`,
		"number for string":  `{"n":1,"cpu":null,"tags":null}`,
		"wrong element type": `{"n":"a","cpu":null,"tags":[1]}`,
	}
	for name, planned := range cases {
		_, err := f.ServeResource(context.Background(), "thing", protocol.OpCreate, &protocol.ResourceRequest{
			Protocol: protocol.Version, Contract: c, Config: json.RawMessage(planned), Planned: json.RawMessage(planned)})
		var le *link.Error
		if !errors.As(err, &le) || le.Code != protocol.CodeInvalidArgument {
			t.Errorf("%s: got %v, want invalid_argument", name, err)
		}
	}
	// Unknown planned values travel as null and are accepted.
	_, err = f.ServeResource(context.Background(), "thing", protocol.OpCreate, &protocol.ResourceRequest{
		Protocol: protocol.Version, Contract: c, Config: json.RawMessage(`{"n":null,"cpu":1.5,"tags":["a"]}`),
		Planned: json.RawMessage(`{"n":"x","cpu":1.5,"tags":["a"]}`)})
	if err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
}

func TestAuthErrorHelpers(t *testing.T) {
	for _, c := range []struct {
		err    *link.Error
		code   string
		status int
	}{
		{link.PermissionDenied("no access to %s", "x"), protocol.CodePermissionDenied, 403},
		{link.Unauthenticated("token expired"), protocol.CodeUnauthenticated, 401},
	} {
		d, pe := link.AsProtocolError(c.err)
		if c.err.Code != c.code || d.Code != c.code || pe.Code != c.code {
			t.Errorf("%s: got %+v %+v", c.code, d, pe)
		}
		if got := protocol.StatusForCode(pe.Code); got != c.status {
			t.Errorf("%s: status %d, want %d", c.code, got, c.status)
		}
	}
	if e := link.PermissionDenied("no access to %s", "x"); e.Summary != "no access to x" {
		t.Errorf("summary %q", e.Summary)
	}
}

func TestRateLimitedCarriesRetryAfter(t *testing.T) {
	e := link.RateLimited(7*time.Second, "slow down")
	d, pe := link.AsProtocolError(e)
	if pe.Code != protocol.CodeRateLimited || pe.RetryAfter != 7*time.Second || d.Code != protocol.CodeRateLimited {
		t.Fatalf("got %+v %+v", d, pe)
	}
	if protocol.StatusForCode(pe.Code) != 429 {
		t.Fatal("rate_limited must map to 429")
	}
}
