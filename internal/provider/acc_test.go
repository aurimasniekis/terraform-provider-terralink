package provider_test

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/provider"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

// fooGateway starts a Foo Link gateway and returns its URL, store and contract.
func fooGateway(t *testing.T) (string, *foolink.Store, *link.Frozen) {
	t.Helper()
	store := foolink.NewStore()
	frozen, err := foolink.New(store)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gateway.MustNew([]*link.Frozen{frozen}))
	t.Cleanup(srv.Close)
	return srv.URL, store, frozen
}

// loadSnapshot writes terralink.hcl into a fresh directory and loads it the
// way the provider binary does at startup.
func loadSnapshot(t *testing.T, hcl string) *snapshot.Snapshot {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "terralink.hcl"), []byte(hcl), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Load(context.Background(), snapshot.Options{Cwd: dir, Getenv: func(string) string { return "" }})
	if err != nil {
		t.Fatalf("snapshot.Load: %v", err)
	}
	return snap
}

func factories(name string, snap *snapshot.Snapshot) map[string]func() (tfprotov6.ProviderServer, error) {
	p := provider.New("test", "", snap, nil)
	return map[string]func() (tfprotov6.ProviderServer, error){name: providerserver.NewProtocol6WithError(p)}
}

func widgetID(store *foolink.Store) string {
	ids := store.IDs()
	if len(ids) != 1 {
		return ""
	}
	return ids[0]
}

func TestAccFooWidgetLifecycle(t *testing.T) {
	url, store, frozen := fooGateway(t)
	snap := loadSnapshot(t, fmt.Sprintf(`link "foo" { source = "%s/terralink/v1/links/foo/schema" }`, url))

	cfg := func(name, region string) string {
		return fmt.Sprintf(`
provider "terralink" {
  endpoint = %q
}

resource "terralink_foo_widget" "a" {
  name   = %q
  region = %q
  tags = {
    team = "platform"
  }
}

data "terralink_foo_widget" "a" {
  id = terralink_foo_widget.a.id
}
`, url, name, region)
	}
	var firstID string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{
			{ // create + data source + computed values
				Config: cfg("alpha", "eu-west"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("terralink_foo_widget.a", "id", regexp.MustCompile(`^wdg-`)),
					resource.TestCheckResourceAttrSet("terralink_foo_widget.a", "created_at"),
					resource.TestCheckResourceAttrSet("terralink_foo_widget.a", "token"),
					resource.TestCheckResourceAttr("terralink_foo_widget.a", "size", "1"),
					resource.TestCheckResourceAttr("terralink_foo_widget.a", "tags.team", "platform"),
					resource.TestCheckResourceAttr("terralink_foo_widget.a", "terralink_contract", frozen.Digest()),
					resource.TestCheckResourceAttr("data.terralink_foo_widget.a", "name", "alpha"),
					func(s *terraform.State) error {
						firstID = s.RootModule().Resources["terralink_foo_widget.a"].Primary.Attributes["id"]
						return nil
					},
				),
			},
			{ // import
				ResourceName:      "terralink_foo_widget.a",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{ // in-place update keeps the id
				Config: cfg("beta", "eu-west"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("terralink_foo_widget.a", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("terralink_foo_widget.a", "name", "beta"),
					func(s *terraform.State) error {
						if id := s.RootModule().Resources["terralink_foo_widget.a"].Primary.Attributes["id"]; id != firstID {
							return fmt.Errorf("update changed id from %s to %s", firstID, id)
						}
						return nil
					},
				),
			},
			{ // replace-on-change attribute
				Config: cfg("beta", "us-east"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("terralink_foo_widget.a", plancheck.ResourceActionReplace),
				}},
				Check: func(s *terraform.State) error {
					if id := s.RootModule().Resources["terralink_foo_widget.a"].Primary.Attributes["id"]; id == firstID {
						return fmt.Errorf("replacement kept id %s", id)
					}
					return nil
				},
			},
			{ // drift: changed remotely -> in-place update back
				PreConfig: func() { store.SetName(widgetID(store), "drifted") },
				Config:    cfg("beta", "us-east"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("terralink_foo_widget.a", plancheck.ResourceActionUpdate),
				}},
			},
			{ // remote deletion -> re-create
				PreConfig: func() { store.Remove(widgetID(store)) },
				Config:    cfg("beta", "us-east"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("terralink_foo_widget.a", plancheck.ResourceActionCreate),
				}},
			},
			{ // validation from the frozen schema, before any API call
				Config:      cfg("Not Valid", "us-east"),
				ExpectError: regexp.MustCompile(`must match the pattern`),
			},
			{
				Config:      cfg("beta", "mars"),
				ExpectError: regexp.MustCompile(`value must be one of`),
			},
			{ // valid configuration again, so the post-test destroy can run
				Config: cfg("beta", "us-east"),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if ids := store.IDs(); len(ids) != 0 {
				return fmt.Errorf("widgets left behind: %v", ids)
			}
			return nil
		},
	})
}

func TestAccIncompatibleGateway(t *testing.T) {
	// The project pins Foo Link 1.0.0, but the runtime gateway serves a
	// different contract. The provider must fail clearly, not adapt.
	url, _, _ := fooGateway(t)
	snap := loadSnapshot(t, fmt.Sprintf(`link "foo" { source = "%s/terralink/v1/links/foo/schema" }`, url))

	store := foolink.NewStore()
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "2.0.0"})
	_ = l.Resource("widget", foolink.WidgetResource(), store)
	_ = l.DataSource("widget", foolink.WidgetDataSource(), foolink.Lookup{Store: store})
	v2, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	other := httptest.NewServer(gateway.MustNew([]*link.Frozen{v2}))
	t.Cleanup(other.Close)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "terralink" {
  endpoint = %q
}
resource "terralink_foo_widget" "a" {
  name   = "a"
  region = "eu-west"
}
`, other.URL),
			ExpectError: regexp.MustCompile(`incompatible Link contract`),
		}},
	})
}

func TestAccInitFailureExposesNoTypes(t *testing.T) {
	p := provider.New("test", "", nil, fmt.Errorf("link %q: fetch definitions: connection refused", "foo"))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){"terralink": providerserver.NewProtocol6WithError(p)},
		Steps: []resource.TestStep{{
			Config:      `resource "terralink_foo_widget" "a" {}`,
			ExpectError: regexp.MustCompile(`Terralink could not\s+load Link definitions`),
		}},
	})
}

func TestAccAliasForOtherLinkIsRejected(t *testing.T) {
	dir := t.TempDir()
	foo := filepath.Join(dir, "foo.json")
	frozen, _ := foolink.New(foolink.NewStore())
	if err := frozen.ExportFile(foo); err != nil {
		t.Fatal(err)
	}
	// A second Link "bar" with the same shape, loaded from a local file.
	l := link.New(link.Info{ID: "bar", Name: "Bar Link", Version: "1.0.0"})
	_ = l.Resource("widget", foolink.WidgetResource(), foolink.NewStore())
	bar, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	if err := bar.ExportFile(filepath.Join(dir, "bar.json")); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gateway.MustNew([]*link.Frozen{frozen, bar}))
	t.Cleanup(srv.Close)
	url := srv.URL
	snap := loadSnapshot(t, fmt.Sprintf("link \"foo\" { source = %q }\nlink \"bar\" { source = %q }\n", foo, filepath.Join(dir, "bar.json")))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "terralink" {
  alias    = "bar"
  link     = "bar"
  endpoint = %q
}
resource "terralink_foo_widget" "a" {
  provider = terralink.bar
  name     = "a"
  region   = "eu-west"
}
`, url),
			ExpectError: regexp.MustCompile(`provider configuration for another Link`),
		}},
	})
}

func TestProviderSchemaIsStable(t *testing.T) {
	url, _, _ := fooGateway(t)
	snap := loadSnapshot(t, fmt.Sprintf(`link "foo" { source = "%s/terralink/v1/links/foo/schema" }`, url))
	server, err := providerserver.NewProtocol6WithError(provider.New("test", "", snap, nil))()
	if err != nil {
		t.Fatal(err)
	}
	first, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range first.Diagnostics {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("schema error: %s: %s", d.Summary, d.Detail)
		}
	}
	want := []string{"terralink_foo_widget"}
	for _, name := range want {
		if _, ok := first.ResourceSchemas[name]; !ok {
			t.Fatalf("missing resource %s; have %v", name, keys(first.ResourceSchemas))
		}
		if _, ok := first.DataSourceSchemas[name]; !ok {
			t.Fatalf("missing data source %s", name)
		}
	}
	desc := first.ResourceSchemas["terralink_foo_widget"].Block.Description
	if !strings.Contains(desc, "Manages a **widget** in the Foo service") {
		t.Fatalf("documentation metadata not exposed: %q", desc)
	}
	for i := 0; i < 5; i++ {
		again, err := server.GetProviderSchema(context.Background(), &tfprotov6.GetProviderSchemaRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(again.ResourceSchemas, first.ResourceSchemas) || !reflect.DeepEqual(again.DataSourceSchemas, first.DataSourceSchemas) || !reflect.DeepEqual(again.Provider, first.Provider) {
			t.Fatal("repeated GetProviderSchema returned a different schema")
		}
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
