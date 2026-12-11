package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
)

func hookConfig(url, target string, version int) string {
	v := ""
	if version > 0 {
		v = fmt.Sprintf("  secret_version = %d\n", version)
	}
	return providerBlock(url, "") + fmt.Sprintf("resource \"tl_ops_hook\" \"h\" {\n  url = %q\n%s}\n", target, v)
}

func issued(s *opslink.Store, want int) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if got := s.SecretsIssued(); got != want {
			return fmt.Errorf("secrets issued = %d, want %d", got, want)
		}
		return nil
	}
}

// A secret returned only by create is kept by read and update
// (link.CarryPrior) and rotated by bumping its version (link.VersionChanged).
func TestAccSecretReturnedOnce(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{
			{
				Config: hookConfig(url, "https://example.com/a", 1),
				Check:  resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr("tl_ops_hook.h", "signing_secret", "whsec-1"), issued(s, 1)),
			},
			{
				// An unrelated change keeps the secret, in the plan too.
				Config: hookConfig(url, "https://example.com/b", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectKnownValue("tl_ops_hook.h", tfjsonpath.New("signing_secret"), knownString("whsec-1")),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr("tl_ops_hook.h", "signing_secret", "whsec-1"), issued(s, 1)),
			},
			{
				// Bumping the version rotates it.
				Config: hookConfig(url, "https://example.com/b", 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectUnknownValue("tl_ops_hook.h", tfjsonpath.New("signing_secret")),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr("tl_ops_hook.h", "signing_secret", "whsec-2"), issued(s, 2)),
			},
		},
	})
}

// After an import the version is null in state. Applying a configuration
// that sets it only records it; the next bump rotates.
func TestAccVersionActionAfterImport(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	id := s.SeedHook("https://example.com/x")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{
			{
				Config:             hookConfig(url, "https://example.com/x", 1),
				ResourceName:       "tl_ops_hook.h",
				ImportState:        true,
				ImportStateId:      id,
				ImportStatePersist: true,
			},
			{
				Config: hookConfig(url, "https://example.com/x", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tl_ops_hook.h", "secret_version", "1"),
					resource.TestCheckNoResourceAttr("tl_ops_hook.h", "signing_secret"),
					issued(s, 1), // only the seeded one: no rotation
				),
			},
			{
				Config: hookConfig(url, "https://example.com/x", 2),
				Check:  resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr("tl_ops_hook.h", "signing_secret", "whsec-2"), issued(s, 2)),
			},
		},
	})
}
