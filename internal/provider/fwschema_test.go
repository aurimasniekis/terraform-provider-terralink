package provider

import (
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func TestDeprecationText(t *testing.T) {
	got := deprecationText(&schema.Deprecation{Message: "legacy_mode has no effect", Since: "1.0.0", Replacement: "remove the attribute", RemovalAfter: "2.0.0"})
	want := "legacy_mode has no effect. Deprecated since 1.0.0. Replacement: remove the attribute. Scheduled for removal after 2.0.0."
	if got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	if got := deprecationText(&schema.Deprecation{Message: "Use v2."}); got != "Use v2." {
		t.Fatalf("got %q", got)
	}
}
