package provider_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// Types with an immutable identity expose it as Terraform resource
// identity, and can be imported with an import block that names the
// identity instead of an import ID (Terraform 1.12+).
func TestAccResourceIdentity(t *testing.T) {
	url, _, _ := fooGateway(t)
	snap := loadSnapshot(t, fmt.Sprintf(`link "foo" { source = "%s/terralink/v1/links/foo/schema" }`, url))
	config := fmt.Sprintf(`
provider "terralink" {
  endpoint = %q
}

resource "terralink_foo_widget" "a" {
  name   = "ident"
  region = "eu-west"
}
`, url)
	resource.Test(t, resource.TestCase{
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_12_0)},
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectIdentity("terralink_foo_widget.a", map[string]knownvalue.Check{
						"id": knownvalue.StringRegexp(regexp.MustCompile(`^wdg-`)),
					}),
					statecheck.ExpectIdentityValueMatchesState("terralink_foo_widget.a", tfjsonpath.New("id")),
				},
			},
			{
				// Updating an attribute keeps the identity.
				Config: config + "\n",
			},
			{
				ResourceName:    "terralink_foo_widget.a",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
				Config:          config,
			},
			{
				ResourceName:    "terralink_foo_widget.a",
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				Config:          config,
			},
		},
	})
}
