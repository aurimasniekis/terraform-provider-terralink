package platformlink_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/platform-link/platformlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
)

func service(name string) map[string]any {
	return map[string]any{"name": name, "container": map[string]any{"image": "busybox"}}
}

func TestOptimisticConcurrency(t *testing.T) {
	store := platformlink.NewStore()
	frozen, err := platformlink.New(store)
	if err != nil {
		t.Fatal(err)
	}
	h := linktest.New(t, frozen)
	st := h.Create("service", service("a"))

	// Someone else changes the service after Terraform last read it.
	store.Mutate(st.Values["id"].(string), func(s map[string]any) { s["replicas"] = 9 })
	cfg := service("a")
	cfg["replicas"] = 4
	if _, err := h.TryUpdate("service", st, cfg); err == nil || !strings.Contains(err.Error(), "changed concurrently") {
		t.Fatalf("stale update accepted: %v", err)
	}
	// After a refresh the update applies.
	fresh := h.Read("service", st)
	if got := h.Update("service", fresh, cfg); fmt.Sprint(got.Values["replicas"]) != "4" {
		t.Fatalf("replicas = %v", got.Values["replicas"])
	}
}

func TestDuplicateNameIsConflict(t *testing.T) {
	frozen, _ := platformlink.New(platformlink.NewStore())
	h := linktest.New(t, frozen)
	h.Create("service", service("dup"))
	if _, err := h.TryCreate("service", service("dup")); err == nil || !strings.Contains(err.Error(), "already in use") {
		t.Fatalf("duplicate accepted: %v", err)
	}
}
