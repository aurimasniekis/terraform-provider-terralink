package provider_test

import (
	"fmt"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/examples/platform-link/platformlink"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/provider"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/linktest"
)

// serve starts a gateway for frozen behind optional faults; the schema is
// loaded from the unfaulted handler so only runtime calls are affected.
func serve(t *testing.T, frozen *link.Frozen, faults ...linktest.Fault) (url string, f *linktest.Faults, schemaURL string) {
	t.Helper()
	g := gateway.MustNew([]*link.Frozen{frozen})
	f = linktest.NewFaults(g, faults...)
	srv := httptest.NewServer(f)
	plain := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	t.Cleanup(plain.Close)
	return srv.URL, f, fmt.Sprintf("%s/terralink/v1/links/%s/schema", plain.URL, frozen.ID())
}

func providerBlock(url string, extra string) string {
	return fmt.Sprintf("provider \"terralink\" {\n  endpoint = %q\n  %s\n}\n", url, extra)
}

func TestAccAsyncOperations(t *testing.T) {
	defer provider.SetPollIntervals(10*time.Millisecond, 20*time.Millisecond)()
	s := opslink.NewStore()
	frozen, err := opslink.New(s)
	if err != nil {
		t.Fatal(err)
	}
	url, faults, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	cfg := func(name string) string {
		return providerBlock(url, "") + fmt.Sprintf("resource \"terralink_ops_job\" \"j\" {\n  name = %q\n}\n", name)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{
			{
				Config: cfg("first"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("terralink_ops_job.j", "status", "done"),
					resource.TestMatchResourceAttr("terralink_ops_job.j", "id", regexp.MustCompile(`^job-`)),
					func(*terraform.State) error {
						if n := faults.Hits("poll"); n < 3 {
							return fmt.Errorf("expected the provider to poll until done, got %d polls", n)
						}
						return nil
					},
				),
			},
			{
				Config: cfg("second"),
				Check:  resource.TestCheckResourceAttr("terralink_ops_job.j", "name", "second"),
			},
		},
		CheckDestroy: func(*terraform.State) error {
			if jobs, ops, _ := s.Counts(); jobs != 0 || ops != 0 {
				return fmt.Errorf("async delete did not finish: jobs=%d ops=%d", jobs, ops)
			}
			return nil
		},
	})
}

// An operation outliving operation_timeout is recorded in state from the
// partial result, and the next refresh resumes polling it.
func TestAccAsyncTimeoutResumesOnRefresh(t *testing.T) {
	defer provider.SetPollIntervals(50*time.Millisecond, 50*time.Millisecond)()
	s := opslink.NewStore()
	s.SetPollsLeft(-1) // never finishes on its own
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	config := providerBlock(url, `operation_timeout = "300ms"`) + "resource \"terralink_ops_job\" \"j\" {\n  name = \"slow\"\n}\n"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{
			{
				Config:      config,
				ExpectError: regexp.MustCompile(`create of terralink_ops_job still in progress`),
			},
			{
				// The partial state (with the id) was saved; the refresh
				// polls the pending operation, which has now finished.
				PreConfig:    func() { s.FinishAll() },
				RefreshState: true,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("terralink_ops_job.j", "id", regexp.MustCompile(`^job-`)),
					resource.TestCheckResourceAttr("terralink_ops_job.j", "status", "done"),
				),
				ExpectNonEmptyPlan: true, // still tainted until untainted
			},
			{
				PreConfig: func() { s.SetPollsLeft(0) },
				Config:    config, // replaces the tainted job; destroy then cleans up
			},
		},
	})
}

// A create whose response is lost is recovered through the natural key:
// the instance is adopted, not duplicated.
func TestAccNaturalKeyRecovery(t *testing.T) {
	s := opslink.NewStore()
	frozen, _ := opslink.New(s)
	url, faults, schemaURL := serve(t, frozen, linktest.Fault{Op: "create", Type: "bucket", Kind: linktest.DropResponse, Times: 1})
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config: providerBlock(url, "") + "resource \"terralink_ops_bucket\" \"b\" {\n  name = \"logs\"\n}\n",
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestMatchResourceAttr("terralink_ops_bucket.b", "id", regexp.MustCompile(`^bkt-`)),
				func(*terraform.State) error {
					if _, _, creates := s.Counts(); creates != 1 || faults.Hits("lookup") != 1 {
						return fmt.Errorf("creates=%d lookups=%d, want 1 and 1", creates, faults.Hits("lookup"))
					}
					return nil
				},
			),
		}},
	})
}

// Without a natural key or idempotency, a lost create response is not
// retried (no duplicate) and the user is told how to recover.
func TestAccAmbiguousCreateIsNotRetried(t *testing.T) {
	store := foolink.NewStore()
	frozen, _ := foolink.New(store)
	url, faults, schemaURL := serve(t, frozen, linktest.Fault{Op: "create", Kind: linktest.DropResponse, Times: 1})
	snap := loadSnapshot(t, fmt.Sprintf(`link "foo" { source = %q }`, schemaURL))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config:      providerBlock(url, "") + "resource \"terralink_foo_widget\" \"w\" {\n  name = \"w\"\n  region = \"eu-west\"\n}\n",
			ExpectError: regexp.MustCompile(`(?s)Create outcome unknown.*import it`),
		}},
	})
	if faults.Hits("create") != 1 || len(store.IDs()) != 1 {
		t.Fatalf("create sent %d times, widgets %v; want exactly one of each", faults.Hits("create"), store.IDs())
	}
}

// Idempotent creates are retried with the same key after a lost response,
// and the service deduplicates them.
func TestAccIdempotentCreateRetry(t *testing.T) {
	store := platformlink.NewStore()
	frozen, _ := platformlink.New(store)
	url, faults, schemaURL := serve(t, frozen,
		linktest.Fault{Op: "create", Kind: linktest.DropResponse, Times: 1},
		linktest.Fault{Op: "read", Kind: linktest.RateLimited, Times: 1, RetryAfter: time.Second})
	snap := loadSnapshot(t, fmt.Sprintf(`link "platform" { source = %q }`, schemaURL))
	config := providerBlock(url, "") + "resource \"terralink_platform_service\" \"s\" {\n  name = \"api\"\n  container = { image = \"x\" }\n}\n"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config: config,
			Check: func(*terraform.State) error {
				if faults.Hits("create") != 2 || store.Creates() != 1 {
					return fmt.Errorf("create requests=%d, services created=%d; want 2 and 1", faults.Hits("create"), store.Creates())
				}
				return nil
			},
		}, {
			Config:           config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		}},
	})
}

// Reads shortly after a write that hit an eventually consistent backend
// are retried within read_after_write instead of dropping the resource.
func TestAccReadAfterWrite(t *testing.T) {
	defer provider.SetPollIntervals(200*time.Millisecond, 200*time.Millisecond)()
	s := opslink.NewStore()
	s.SetVisibleAfter(2 * time.Second)
	frozen, _ := opslink.New(s)
	url, _, schemaURL := serve(t, frozen)
	snap := loadSnapshot(t, fmt.Sprintf(`link "ops" { source = %q }`, schemaURL))
	config := providerBlock(url, "") + "resource \"terralink_ops_record\" \"r\" {\n  value = \"v\"\n}\n"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories("terralink", snap),
		Steps: []resource.TestStep{{
			Config: config,
		}, {
			Config:           config,
			ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
		}},
	})
}
