package provider

import "testing"

func TestSameProviderType(t *testing.T) {
	own := DefaultAddress
	for addr, want := range map[string]bool{
		"registry.terraform.io/aurimasniekis/terralink": true,
		"registry.opentofu.org/aurimasniekis/terralink": true,
		"app.terraform.io/acme/terralink":               true,
		"terraform.example.com/mirror/terralink":        true,
		"registry.terraform.io/hashicorp/aws":           false,
		"registry.terraform.io/acme/terralinkx":         false,
		"":                                              false,
	} {
		if got := sameProviderType(addr, own); got != want {
			t.Errorf("sameProviderType(%q) = %v, want %v", addr, got, want)
		}
	}
}
