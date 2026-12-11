package provider_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
)

// profileConfig renders a tl_ops_profile; empty strings leave an argument out.
func profileConfig(url, name, description, region, tier string) string {
	body := fmt.Sprintf("  name = %q\n", name)
	for _, kv := range [][2]string{{"description", description}, {"region", region}, {"tier", tier}} {
		if kv[1] != "" {
			body += fmt.Sprintf("  %s = %q\n", kv[0], kv[1])
		}
	}
	return providerBlock(url, "") + "resource \"tl_ops_profile\" \"p\" {\n" + body + "}\n"
}

func known(attr, want string) plancheck.PlanCheck {
	return plancheck.ExpectKnownValue("tl_ops_profile.p", tfjsonpath.New(attr), knownvalue.StringExact(want))
}

func knownString(want string) knownvalue.Check { return knownvalue.StringExact(want) }

func unknown(attr string) plancheck.PlanCheck {
	return plancheck.ExpectUnknownValue("tl_ops_profile.p", tfjsonpath.New(attr))
}

// keep_prior plans the prior value of unconfigured computed attributes on
// update (ADR 0012): cases 1-4 of the design.
func TestAccKeepPrior(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	update := plancheck.ExpectResourceAction("tl_ops_profile.p", plancheck.ResourceActionUpdate)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{
			{
				Config: profileConfig(url, "Web App", "", "eu", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tl_ops_profile.p", "tier", "standard"),
					resource.TestCheckResourceAttr("tl_ops_profile.p", "slug", "web-app"),
					resource.TestCheckResourceAttr("tl_ops_profile.p", "revision", "1"),
				),
			},
			{
				// 1. An unrelated change keeps tier and slug; revision is unknown.
				Config: profileConfig(url, "Web App", "first", "eu", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					update, known("tier", "standard"), known("slug", "web-app"), unknown("revision"),
				}},
				Check: resource.TestCheckResourceAttr("tl_ops_profile.p", "revision", "2"),
			},
			{
				// 2. A rename recomputes slug; tier is kept.
				Config: profileConfig(url, "Web Shop", "first", "eu", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					update, known("tier", "standard"), unknown("slug"), unknown("revision"),
				}},
				Check: resource.TestCheckResourceAttr("tl_ops_profile.p", "slug", "web-shop"),
			},
			{
				// 3a. A configured value is planned as configured.
				Config:           profileConfig(url, "Web Shop", "first", "eu", "gold"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{update, known("tier", "gold"), known("slug", "web-shop")}},
				Check:            resource.TestCheckResourceAttr("tl_ops_profile.p", "tier", "gold"),
			},
			{
				// 3b. Removing it from configuration keeps the last value
				// (the documented trade-off): nothing to change.
				Config:           profileConfig(url, "Web Shop", "first", "eu", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr("tl_ops_profile.p", "tier", "gold"),
			},
			{
				// 3c. ...and an unrelated change still keeps it.
				Config:           profileConfig(url, "Web Shop", "second", "eu", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{update, known("tier", "gold")}},
				Check:            resource.TestCheckResourceAttr("tl_ops_profile.p", "tier", "gold"),
			},
			{
				// 4. A replacement plans a create: every computed value is unknown.
				Config: profileConfig(url, "Web Shop", "second", "us", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("tl_ops_profile.p", plancheck.ResourceActionDestroyBeforeCreate),
					unknown("tier"), unknown("slug"), unknown("revision"), unknown("id"),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tl_ops_profile.p", "tier", "standard"),
					resource.TestCheckResourceAttr("tl_ops_profile.p", "revision", "1"),
				),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if n := s.Profiles(); n != 0 {
				return fmt.Errorf("%d profiles left", n)
			}
			return nil
		},
	})
}

// 5. After an import, a configuration matching the object plans nothing,
// and the next unrelated change keeps the imported values.
func TestAccKeepPriorAfterImport(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	id := s.SeedProfile("Imported", "gold")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{
			{
				Config:             profileConfig(url, "Imported", "", "", ""),
				ResourceName:       "tl_ops_profile.p",
				ImportState:        true,
				ImportStateId:      id,
				ImportStatePersist: true,
			},
			{
				Config:           profileConfig(url, "Imported", "", "", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				Config: profileConfig(url, "Imported", "now managed", "", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					known("tier", "gold"), known("slug", "imported"), unknown("revision"),
				}},
			},
		},
	})
}

// 6. A gateway that changes an unconfigured keep_prior value on update
// breaks the contract, and the error names the attribute.
func TestAccKeepPriorContractViolation(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{
			{Config: profileConfig(url, "App", "", "", "")},
			{
				PreConfig:   func() { s.SetBreakTier(true) },
				Config:      profileConfig(url, "App", "changed", "", ""),
				ExpectError: regexp.MustCompile(`(?s)Attribute: tier\s+planned "standard", returned "premium".*Error code: contract_violation`),
			},
			{
				// Back to a correct gateway: the refresh adopts the value
				// the broken update stored, and the update applies.
				PreConfig: func() { s.SetBreakTier(false) },
				Config:    profileConfig(url, "App", "changed", "", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("tl_ops_profile.p", "tier", "premium"),
					resource.TestCheckResourceAttr("tl_ops_profile.p", "description", "changed"),
				),
			},
		},
	})
}
