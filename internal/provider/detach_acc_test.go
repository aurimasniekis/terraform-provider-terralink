package provider_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
)

// Destroying a detach_on_delete resource succeeds and leaves the object in
// place (the destroy-plan warning is checked end to end in internal/e2e).
func TestAccDetachOnDelete(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("tl", snap),
		Steps: []resource.TestStep{{
			Config: providerBlock(url, "") + "resource \"tl_ops_attachment\" \"a\" {\n  target = \"shared\"\n}\n",
			Check:  resource.TestCheckResourceAttr("tl_ops_attachment.a", "id", "att-shared"),
		}},
		CheckDestroy: func(*terraform.State) error {
			if exists, attached := s.Attachment("att-shared"); !exists || attached {
				return fmt.Errorf("after destroy: exists=%v attached=%v, want the object kept and detached", exists, attached)
			}
			return nil
		},
	})
}
