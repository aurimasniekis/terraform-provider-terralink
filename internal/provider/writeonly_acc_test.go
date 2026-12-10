package provider_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
)

func fp(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:4])
}

// Write-only values reach the gateway on create and update but are never
// stored in plan or state (Terraform 1.11+).
func TestAccWriteOnly(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	cfg := func(value string, version int) string {
		return providerBlock(url, "") + fmt.Sprintf(`
resource "terralink_ops_secret" "s" {
  name          = "db"
  value_wo      = %q
  value_version = %d
}
`, value, version)
	}
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{
			{
				Config: cfg("first", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("terralink_ops_secret.s", "fingerprint", fp("first")),
					resource.TestCheckNoResourceAttr("terralink_ops_secret.s", "value_wo"),
				),
			},
			{
				// Changing only the write-only value plans nothing:
				// Terraform cannot see it. That is why the version exists.
				Config:           cfg("second", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr("terralink_ops_secret.s", "fingerprint", fp("first")),
			},
			{
				Config: cfg("second", 2),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction("terralink_ops_secret.s", plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("terralink_ops_secret.s", "fingerprint", fp("second")),
					resource.TestCheckNoResourceAttr("terralink_ops_secret.s", "value_wo"),
				),
			},
		},
	})
}

// Older Terraform cannot keep a value out of state, so setting a
// write-only attribute fails with an explanation instead of storing it.
func TestAccWriteOnlyRejectedBefore111(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipAbove(version.Must(version.NewVersion("1.10.999")))},
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config:      providerBlock(url, "") + "resource \"terralink_ops_secret\" \"s\" {\n  name = \"db\"\n  value_wo = \"x\"\n}\n",
			ExpectError: regexp.MustCompile(`(?i)write-?only`),
		}},
	})
}
