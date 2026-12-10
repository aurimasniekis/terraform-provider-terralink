package provider_test

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/platform-link/platformlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

func platformGateway(t *testing.T) (string, *platformlink.Store, *link.Frozen) {
	t.Helper()
	store := platformlink.NewStore()
	frozen, err := platformlink.New(store)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(gateway.MustNew([]*link.Frozen{frozen}))
	t.Cleanup(srv.Close)
	return srv.URL, store, frozen
}

const fullService = `
resource "terralink_platform_service" "s" {
  name     = "api"
  replicas = %d
  cpu      = %s
  public   = true
  labels   = { env = "prod", team = "core" }
  ports    = [443, 80]
  allowed_cidrs = [%s]
  owner = {
    team  = "core"
    email = "core@example.com"
  }
  container = {
    image      = %q
    command    = ["serve", "--port", "443"]
    env        = { LOG_LEVEL = "info" }
    secret_env = { DB_PASSWORD = "hunter2" }
  }
  volume = [
    { name = "data", size_gb = 10, mount_path = "/data" },
    { name = "cache", size_gb = 1, mount_path = "/cache", read_only = true },
  ]
  health_check = [
    { path = "/healthz", interval = 10 },
    { path = "/ready" },
  ]
  route = {
    "api.example.com" = { path_prefix = "/", weight = 100 }
    "www.example.com" = { path_prefix = "/api" }
  }
}

data "terralink_platform_service" "s" {
  name = terralink_platform_service.s.name
}
`

func TestAccPlatformServiceFullSchema(t *testing.T) {
	url, store, _ := platformGateway(t)
	snap := loadSnapshot(t, fmt.Sprintf(`link "platform" { source = "%s/terralink/v1/links/platform/schema" }`, url))
	provider := fmt.Sprintf("provider \"terralink\" {\n  endpoint = %q\n}\n", url)
	cfg := func(replicas int, cpu, cidrs, image string) string {
		return provider + fmt.Sprintf(fullService, replicas, cpu, cidrs, image)
	}
	const r = "terralink_platform_service.s"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{
			{
				Config: cfg(3, "1.000000000000000000000000001", `"10.0.0.0/8", "192.168.0.0/16"`, "nginx:1.27"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(r, "id", regexp.MustCompile(`^svc-`)),
					resource.TestCheckResourceAttr(r, "tier", "standard"), // string default
					resource.TestCheckResourceAttr(r, "replicas", "3"),
					// arbitrary-precision number survives the round trip exactly
					resource.TestCheckResourceAttr(r, "cpu", "1.000000000000000000000000001"),
					resource.TestCheckResourceAttr(r, "public", "true"),
					resource.TestCheckResourceAttr(r, "labels.team", "core"),
					resource.TestCheckResourceAttr(r, "ports.#", "2"),
					resource.TestCheckResourceAttr(r, "ports.0", "443"), // list order kept
					resource.TestCheckTypeSetElemAttr(r, "allowed_cidrs.*", "192.168.0.0/16"),
					resource.TestCheckResourceAttr(r, "owner.email", "core@example.com"),
					resource.TestCheckResourceAttr(r, "container.command.2", "443"),
					resource.TestCheckResourceAttr(r, "container.secret_env.DB_PASSWORD", "hunter2"),
					resource.TestCheckResourceAttr(r, "volume.0.read_only", "false"), // nested default
					resource.TestCheckResourceAttr(r, "volume.1.read_only", "true"),
					resource.TestCheckTypeSetElemNestedAttrs(r, "health_check.*", map[string]string{"path": "/ready"}),
					resource.TestCheckResourceAttr(r, "route.www.example.com.path_prefix", "/api"),
					resource.TestCheckResourceAttr(r, "status.phase", "running"),
					resource.TestCheckResourceAttr(r, "status.ready_replicas", "3"),
					resource.TestCheckResourceAttrSet(r, "api_key"),
					resource.TestCheckResourceAttr("data.terralink_platform_service.s", "cpu", "1.000000000000000000000000001"),
					resource.TestCheckResourceAttr("data.terralink_platform_service.s", "status.ready_replicas", "3"),
				),
			},
			{ // reordering a set is not a change
				Config:           cfg(3, "1.000000000000000000000000001", `"192.168.0.0/16", "10.0.0.0/8"`, "nginx:1.27"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{ // nested and scalar in-place update; computed status follows
				Config: cfg(5, "0.5", `"10.0.0.0/8"`, "nginx:1.28"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(r, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(r, "container.image", "nginx:1.28"),
					resource.TestCheckResourceAttr(r, "cpu", "0.5"),
					resource.TestCheckResourceAttr(r, "allowed_cidrs.#", "1"),
					resource.TestCheckResourceAttr(r, "status.ready_replicas", "5"),
				),
			},
			{
				ResourceName:      r,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{ // drift in a nested attribute is detected and corrected
				PreConfig: func() {
					store.Mutate(store.IDs()[0], func(s map[string]any) {
						s["container"].(map[string]any)["image"] = "evil:latest"
					})
				},
				Config: cfg(5, "0.5", `"10.0.0.0/8"`, "nginx:1.28"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(r, plancheck.ResourceActionUpdate),
				}},
				Check: func(*terraform.State) error {
					s, _ := store.Get(store.IDs()[0])
					if img := s["container"].(map[string]any)["image"]; img != "nginx:1.28" {
						return fmt.Errorf("drift not corrected: %v", img)
					}
					return nil
				},
			},
			{ // nested validator
				Config:      provider + `resource "terralink_platform_service" "bad" {` + "\n" + `  name = "bad"` + "\n" + `  container = { image = "x" }` + "\n" + `  volume = [{ name = "v", size_gb = 0, mount_path = "/v" }]` + "\n}\n",
				ExpectError: regexp.MustCompile(`must be at least 1`),
			},
			{ // collection size validator
				Config:      provider + `resource "terralink_platform_service" "bad" {` + "\n" + `  name = "bad"` + "\n" + `  container = { image = "x" }` + "\n" + `  ports = []` + "\n}\n",
				ExpectError: regexp.MustCompile(`at least 1 elements`),
			},
			{ // valid again, so the post-test destroy can run
				Config: cfg(5, "0.5", `"10.0.0.0/8"`, "nginx:1.28"),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if ids := store.IDs(); len(ids) != 0 {
				return fmt.Errorf("services left behind: %v", ids)
			}
			return nil
		},
	})
}

// Minimal configuration: every optional+computed attribute takes its
// documented default and the plan after apply is empty.
func TestAccPlatformServiceDefaults(t *testing.T) {
	url, store, _ := platformGateway(t)
	snap := loadSnapshot(t, fmt.Sprintf(`link "platform" { source = "%s/terralink/v1/links/platform/schema" }`, url))
	const r = "terralink_platform_service.min"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
provider "terralink" {
  endpoint = %q
}
resource "terralink_platform_service" "min" {
  name      = "min"
  container = { image = "busybox" }
}
`, url),
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(r, "tier", "standard"),
				resource.TestCheckResourceAttr(r, "replicas", "2"),
				resource.TestCheckResourceAttr(r, "cpu", "0.25"),
				resource.TestCheckResourceAttr(r, "public", "false"),
				resource.TestCheckNoResourceAttr(r, "labels"),
				resource.TestCheckNoResourceAttr(r, "owner"),
				func(*terraform.State) error {
					s, _ := store.Get(store.IDs()[0])
					if s["labels"] != nil || s["volume"] != nil {
						return fmt.Errorf("unset optional values reached the service as non-null: %v", mustJSON(s))
					}
					return nil
				},
			),
		}, {
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			Config: fmt.Sprintf(`
provider "terralink" {
  endpoint = %q
}
resource "terralink_platform_service" "min" {
  name      = "min"
  container = { image = "busybox" }
}
`, url),
		}},
	})
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
