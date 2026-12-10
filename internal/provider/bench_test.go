package provider_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/provider"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

type noop struct{}

func (noop) Create(context.Context, *link.CreateRequest) (*link.CreateResponse, error) {
	return nil, nil
}
func (noop) Read(context.Context, *link.ReadRequest) (*link.ReadResponse, error) { return nil, nil }
func (noop) Update(context.Context, *link.UpdateRequest) (*link.UpdateResponse, error) {
	return nil, nil
}
func (noop) Delete(context.Context, *link.DeleteRequest) error { return nil }

// BenchmarkProviderStartup measures what every Terraform command pays per
// provider process before serving: loading and verifying the definition
// (a local file here, no network) and building framework schemas.
func BenchmarkProviderStartup(b *testing.B) {
	for _, size := range []struct{ n, m int }{{1, 10}, {50, 30}, {200, 50}} {
		l := link.New(link.Info{ID: "big", Name: "Big Link", Version: "1.0.0"})
		for i := range size.n {
			attrs := map[string]*schema.Attribute{"id": {Type: schema.TypeString, Computed: true, Stable: true}}
			for j := range size.m {
				attrs[fmt.Sprintf("attr_%d", j)] = &schema.Attribute{Type: schema.TypeString, Optional: true, Description: "Documented attribute."}
			}
			attrs["nested"] = &schema.Attribute{Type: schema.TypeNested, Nesting: schema.NestingList, Optional: true,
				Attributes: map[string]*schema.Attribute{"key": {Type: schema.TypeString, Required: true}}}
			_ = l.Resource(fmt.Sprintf("type_%d", i), schema.Resource{Identity: schema.Identity{Attributes: []string{"id"}},
				Lifecycle: schema.Lifecycle{Update: true}, Attributes: attrs}, noop{})
		}
		frozen, err := l.Freeze()
		if err != nil {
			b.Fatal(err)
		}
		dir := b.TempDir()
		if err := frozen.ExportFile(filepath.Join(dir, "big.json")); err != nil {
			b.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(dir, "terralink.hcl"), []byte(`link "big" { source = "./big.json" }`), 0o600)
		b.Run(fmt.Sprintf("%dtypes_x_%dattrs", size.n, size.m), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				snap, err := snapshot.Load(context.Background(), snapshot.Options{Cwd: dir, Getenv: func(string) string { return "" }})
				if err != nil {
					b.Fatal(err)
				}
				p := provider.New("bench", "", snap, nil)
				if len(p.Resources(context.Background())) != size.n {
					b.Fatal("types missing")
				}
			}
		})
	}
}
