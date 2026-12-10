package fiberadapter_test

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"

	fiberadapter "github.com/aurimasniekis/terraform-provider-terralink/sdk/adapters/fiber"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/conformance"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

type store struct{ items map[string]map[string]any }

func (s *store) Create(ctx context.Context, r *link.CreateRequest) (*link.CreateResponse, error) {
	if _, ok := fiberadapter.FiberCtx(ctx); !ok {
		return nil, link.Errorf(protocol.CodeInternal, "no fiber context")
	}
	m, _ := r.Planned.Map()
	m["id"] = "n-" + m["name"].(string)
	s.items[m["id"].(string)] = m
	return &link.CreateResponse{State: m}, nil
}
func (s *store) Read(_ context.Context, r *link.ReadRequest) (*link.ReadResponse, error) {
	id, _ := r.Prior.String("id")
	if m, ok := s.items[id]; ok {
		return &link.ReadResponse{State: m}, nil
	}
	return nil, link.NotFound("note %s", id)
}
func (s *store) Update(_ context.Context, r *link.UpdateRequest) (*link.UpdateResponse, error) {
	m, _ := r.Planned.Map()
	s.items[m["id"].(string)] = m
	return &link.UpdateResponse{State: m}, nil
}
func (s *store) Delete(_ context.Context, r *link.DeleteRequest) error {
	id, _ := r.Prior.String("id")
	delete(s.items, id)
	return nil
}

func TestFiberConformance(t *testing.T) {
	l := link.New(link.Info{ID: "notes", Name: "Notes Link", Version: "1.0.0"})
	_ = l.Resource("note", schema.Resource{
		Identity:  schema.Identity{Attributes: []string{"id"}},
		Lifecycle: schema.Lifecycle{Update: true},
		Attributes: map[string]*schema.Attribute{
			"id":   {Type: schema.TypeString, Computed: true, Stable: true},
			"name": {Type: schema.TypeString, Required: true, ReplaceOnChange: true},
			"body": {Type: schema.TypeString, Optional: true},
		},
	}, &store{items: map[string]map[string]any{}})
	frozen, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := schema.Parse(frozen.Pretty())
	// Mounted in a group with service middleware, as a real service would.
	g := gateway.MustNew([]*link.Frozen{frozen}, gateway.WithMaxBodyBytes(64<<10), gateway.WithPathPrefix("/api"))
	app := fiber.New()
	api := app.Group("/api", func(c fiber.Ctx) error {
		c.Set("X-Service", "notes")
		return c.Next()
	})
	fiberadapter.Mount(api, g)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = app.Listener(ln, fiber.ListenConfig{DisableStartupMessage: true}) }()
	defer func() { _ = app.Shutdown() }()
	endpoint := "http://" + ln.Addr().String() + "/api"

	rep, err := conformance.Run(context.Background(), conformance.Config{
		Endpoint: endpoint, Document: doc,
		Fixtures: conformance.Fixtures{Resources: map[string]conformance.ResourceFixture{
			"note": {Create: map[string]any{"name": "a", "body": "x"}, Update: map[string]any{"name": "a", "body": "y"}},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + rep.String())
	if rep.Failed() {
		t.Fatal("fiber adapter failed conformance")
	}

	// The gateway's body limit applies through the adapter.
	big := make([]byte, 65<<10)
	resp, err := http.Post(endpoint+"/terralink/v1/links/notes/handshake", "application/json", bytes.NewReader(big))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: status %d", resp.StatusCode)
	}
}
