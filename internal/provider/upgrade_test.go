package provider_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/value"
)

// v0Widgets serves the old (schema version 0) widget shape, where the
// display name was called "label" and an obsolete "legacy" attribute
// existed, on top of the current store.
type v0Widgets struct{ store *foolink.Store }

func toV0(state any) map[string]any {
	b, _ := json.Marshal(state)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	m["label"] = m["name"]
	delete(m, "name")
	m["legacy"] = "v0"
	return m
}

func fromV0(o value.Object) value.Object {
	var m map[string]any
	_ = o.Decode(&m)
	m["name"] = m["label"]
	delete(m, "label")
	delete(m, "legacy")
	b, _ := json.Marshal(m)
	out, _ := value.FromJSON(b, nil)
	return out
}

func (h v0Widgets) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	r, err := h.store.Create(ctx, &link.CreateRequest{RequestInfo: req.RequestInfo, Planned: fromV0(req.Planned)})
	if err != nil {
		return nil, err
	}
	return &link.CreateResponse{State: toV0(r.State)}, nil
}

func (h v0Widgets) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
	r, err := h.store.Read(ctx, &link.ReadRequest{RequestInfo: req.RequestInfo, Prior: fromV0(req.Prior)})
	if err != nil {
		return nil, err
	}
	return &link.ReadResponse{State: toV0(r.State)}, nil
}

func (h v0Widgets) Update(context.Context, *link.UpdateRequest) (*link.UpdateResponse, error) {
	return nil, link.Errorf("unsupported", "not used in this test")
}

func (h v0Widgets) Delete(ctx context.Context, req *link.DeleteRequest) error {
	return h.store.Delete(ctx, &link.DeleteRequest{RequestInfo: req.RequestInfo, Prior: fromV0(req.Prior)})
}

func widgetV0() schema.Resource {
	r := foolink.WidgetResource()
	r.Lifecycle.Import = false
	attrs := map[string]*schema.Attribute{}
	for k, v := range r.Attributes {
		attrs[k] = v
	}
	attrs["label"] = attrs["name"]
	delete(attrs, "name")
	attrs["legacy"] = &schema.Attribute{Type: schema.TypeString, Computed: true}
	r.Attributes = attrs
	return r
}

func widgetV1() schema.Resource {
	r := foolink.WidgetResource()
	r.Lifecycle.Import = false
	r.SchemaVersion = 1
	r.Migrations = []schema.Migration{{From: 0, Ops: []schema.MigrationOp{
		{Rename: &schema.RenameOp{From: "label", To: "name"}},
		{Drop: &schema.DropOp{Attribute: "legacy"}},
	}}}
	return r
}

// State written under schema version 0 is upgraded by the Link's
// declarative migrations when the project adopts version 1: no diff, no
// replacement, and the renamed value is preserved.
func TestAccDeclarativeStateUpgrade(t *testing.T) {
	store := foolink.NewStore()
	l0 := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})
	_ = l0.Resource("widget", widgetV0(), v0Widgets{store})
	v0, err := l0.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	l1 := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "2.0.0"})
	_ = l1.Resource("widget", widgetV1(), store)
	v1, err := l1.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gateway.MustNew([]*link.Frozen{v0, v1}))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	write := func(f *link.Frozen, name string) string {
		p := dir + "/" + name
		if err := f.ExportFile(p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	snap0 := loadSnapshot(t, fmt.Sprintf(`link "foo" { source = %q }`, write(v0, "v0.json")))
	snap1 := loadSnapshot(t, fmt.Sprintf(`link "foo" { source = %q }`, write(v1, "v1.json")))

	provider := fmt.Sprintf("provider \"terralink\" {\n  endpoint = %q\n}\n", srv.URL)
	resource.Test(t, resource.TestCase{
		Steps: []resource.TestStep{
			{
				ProtoV6ProviderFactories: factories("terralink", snap0),
				Config: provider + `
resource "terralink_foo_widget" "a" {
  label  = "upgraded"
  region = "eu-west"
}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("terralink_foo_widget.a", "label", "upgraded"),
					resource.TestCheckResourceAttr("terralink_foo_widget.a", "legacy", "v0"),
				),
			},
			{
				ProtoV6ProviderFactories: factories("terralink", snap1),
				Config: provider + `
resource "terralink_foo_widget" "a" {
  name   = "upgraded"
  region = "eu-west"
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectEmptyPlan(),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("terralink_foo_widget.a", "name", "upgraded"),
					resource.TestCheckNoResourceAttr("terralink_foo_widget.a", "label"),
					resource.TestCheckNoResourceAttr("terralink_foo_widget.a", "legacy"),
				),
			},
		},
	})
}
