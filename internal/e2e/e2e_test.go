// Package e2e drives the real provider binary through the real Terraform
// CLI, the way users run it: Terraform starts one provider process per
// provider configuration (and more for schema loading), in the working
// directory, possibly concurrently. These behaviours cannot be observed
// with in-process test servers, which share one process across aliases.
//
// Run with: TF_ACC=1 go test ./internal/e2e/
package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/cache"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/testlinks/opslink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
)

var (
	terraformBin string
	cliConfig    string
)

func TestMain(m *testing.M) {
	if os.Getenv("TF_ACC") == "" {
		fmt.Println("skipping e2e tests: set TF_ACC=1")
		os.Exit(0)
	}
	terraformBin = os.Getenv("TF_ACC_TERRAFORM_PATH")
	if terraformBin == "" {
		p, err := exec.LookPath("terraform")
		if err != nil {
			fmt.Println("e2e: terraform not found; set TF_ACC_TERRAFORM_PATH")
			os.Exit(1)
		}
		terraformBin = p
	}
	dir, err := os.MkdirTemp("", "terralink-e2e-")
	if err != nil {
		panic(err)
	}
	bin := filepath.Join(dir, "terraform-provider-terralink")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "github.com/aurimasniekis/terraform-provider-terralink")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Println("e2e: building provider:", err)
		os.Exit(1)
	}
	cliConfig = filepath.Join(dir, "terraformrc")
	rc := fmt.Sprintf("provider_installation {\n  dev_overrides {\n    \"aurimasniekis/terralink\" = %q\n  }\n  direct {}\n}\n", filepath.ToSlash(dir))
	if err := os.WriteFile(cliConfig, []byte(rc), 0o600); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type workspace struct {
	t   *testing.T
	dir string
	env []string
}

func newWorkspace(t *testing.T, files map[string]string) *workspace {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &workspace{t: t, dir: dir}
}

// run executes terraform with -chdir, so the provider's working directory
// is the root module, as in normal use.
func (w *workspace) run(env []string, args ...string) (string, error) {
	w.t.Helper()
	full := append([]string{"-chdir=" + w.dir}, args...)
	cmd := exec.Command(terraformBin, full...)
	cmd.Env = append(cleanEnv(), "TF_CLI_CONFIG_FILE="+cliConfig, "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1")
	cmd.Env = append(cmd.Env, env...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func (w *workspace) mustRun(env []string, args ...string) string {
	w.t.Helper()
	out, err := w.run(env, args...)
	if err != nil {
		w.t.Fatalf("terraform %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// cleanEnv drops variables from the developer's shell that would change
// Terraform or TerraLink behaviour (and avoids leaking TF_VAR_ secrets
// into test output).
func cleanEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(k, "TF_") || strings.HasPrefix(k, "TERRALINK_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func gatewayFor(t *testing.T, frozen ...*link.Frozen) string {
	t.Helper()
	srv := httptest.NewServer(gateway.MustNew(frozen))
	t.Cleanup(srv.Close)
	return srv.URL
}

func fooVersion(t *testing.T, version string, store *foolink.Store) *link.Frozen {
	t.Helper()
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: version})
	_ = l.Resource("widget", foolink.WidgetResource(), store)
	_ = l.DataSource("widget", foolink.WidgetDataSource(), foolink.Lookup{Store: store})
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

const requiredTL = `
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}
`

const requiredTerralink = `
terraform {
  required_providers {
    terralink = { source = "aurimasniekis/terralink" }
  }
}
`

// Two aliases of the same Link, each pointing at a different server, with
// a custom prefix ("terralink" instead of the default "tl"). Terraform runs
// these as separate, concurrent provider processes that all resolve the same .terralink.cache.
func TestAliasesTalkToTheirOwnServers(t *testing.T) {
	euStore, usStore := foolink.NewStore(), foolink.NewStore()
	euFrozen, _ := foolink.New(euStore)
	usFrozen, _ := foolink.New(usStore)
	euURL, usURL := gatewayFor(t, euFrozen), gatewayFor(t, usFrozen)

	w := newWorkspace(t, map[string]string{
		"terralink.hcl": fmt.Sprintf("terralink {\n  version = 1\n  prefix  = \"terralink\"\n}\n\nlink \"foo\" {\n  source = \"%s/terralink/v1/links/foo/schema\"\n  digest = %q\n}\n", euURL, euFrozen.Digest()),
		"main.tf": requiredTerralink + fmt.Sprintf(`
provider "terralink" {
  alias    = "eu"
  link     = "foo"
  endpoint = %q
}

provider "terralink" {
  alias    = "us"
  link     = "foo"
  endpoint = %q
}

resource "terralink_foo_widget" "eu" {
  provider = terralink.eu
  name     = "eu-widget"
  region   = "eu-west"
}

resource "terralink_foo_widget" "us" {
  provider = terralink.us
  name     = "us-widget"
  region   = "us-east"
}

data "terralink_foo_widget" "us" {
  provider = terralink.us
  id       = terralink_foo_widget.us.id
}

output "us_name" {
  value = data.terralink_foo_widget.us.name
}
`, euURL, usURL),
	})

	w.mustRun(nil, "apply", "-auto-approve", "-input=false")
	if len(euStore.IDs()) != 1 || len(usStore.IDs()) != 1 {
		t.Fatalf("expected one widget per server, got eu=%v us=%v", euStore.IDs(), usStore.IDs())
	}
	if w, _ := euStore.Get(euStore.IDs()[0]); w.Name != "eu-widget" {
		t.Fatalf("eu server holds %q", w.Name)
	}
	if out := w.mustRun(nil, "output", "-raw", "us_name"); out != "us-widget" {
		t.Fatalf("data source via us alias returned %q", out)
	}
	// The cache was written next to terralink.hcl (the -chdir directory).
	if _, err := cache.Read(filepath.Join(w.dir, cache.FileName)); err != nil {
		t.Fatalf("cache: %v", err)
	}
	if out := w.mustRun(nil, "plan", "-detailed-exitcode", "-input=false"); !strings.Contains(out, "No changes") {
		t.Fatalf("second plan not empty:\n%s", out)
	}

	// Schema introspection exposes documentation under the custom prefix.
	schemaOut := w.mustRun(nil, "providers", "schema", "-json")
	var ps struct {
		ProviderSchemas map[string]struct {
			ResourceSchemas map[string]struct {
				Block struct {
					Description string `json:"description"`
				} `json:"block"`
			} `json:"resource_schemas"`
		} `json:"provider_schemas"`
	}
	if err := json.Unmarshal([]byte(schemaOut), &ps); err != nil {
		t.Fatal(err)
	}
	rs := ps.ProviderSchemas["registry.terraform.io/aurimasniekis/terralink"].ResourceSchemas["terralink_foo_widget"]
	if !strings.Contains(rs.Block.Description, "widget") {
		t.Fatalf("terralink_foo_widget missing or undocumented in providers schema -json: %+v", ps)
	}

	w.mustRun(nil, "destroy", "-auto-approve", "-input=false")
	if len(euStore.IDs())+len(usStore.IDs()) != 0 {
		t.Fatal("destroy left widgets")
	}
}

// A saved plan made under one contract must not be applied under another,
// even if the apply process legitimately resolved newer definitions.
func TestSavedPlanRejectsContractChange(t *testing.T) {
	store := foolink.NewStore()
	v1, v2 := fooVersion(t, "1.0.0", store), fooVersion(t, "1.1.0", store)
	// The gateway serves both contracts so that only TerraLink's own
	// contract enforcement can catch the switch.
	runtimeURL := gatewayFor(t, v1, v2)
	schemaHost := newMutableSchema(t, v1)

	w := newWorkspace(t, map[string]string{
		"terralink.hcl": fmt.Sprintf("link \"foo\" {\n  source = %q\n}\n", schemaHost.url),
		"main.tf": `
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}
provider "tl" {
  endpoint = "` + runtimeURL + `"
}
resource "tl_foo_widget" "a" {
  name   = "a"
  region = "eu-west"
}
`,
	})
	w.mustRun(nil, "plan", "-out=tfplan", "-input=false")

	schemaHost.set(v2)
	// Without an explicit refresh the apply process reuses the cache.
	// Simulate an operator refreshing between plan and apply.
	out, err := w.run([]string{"TERRALINK_REFRESH=all"}, "apply", "-input=false", "tfplan")
	if err == nil {
		t.Fatalf("apply of a plan from another contract succeeded:\n%s", out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	if !strings.Contains(flat, "inconsistent final plan") || !strings.Contains(flat, v1.Digest()) || !strings.Contains(flat, v2.Digest()) {
		t.Fatalf("unexpected failure:\n%s", out)
	}
	if len(store.IDs()) != 0 {
		t.Fatalf("widget created despite contract mismatch: %v", store.IDs())
	}

	// A fresh plan under the new contract applies cleanly.
	w.mustRun(nil, "apply", "-auto-approve", "-input=false")
	if len(store.IDs()) != 1 {
		t.Fatalf("widgets: %v", store.IDs())
	}
	w.mustRun(nil, "destroy", "-auto-approve", "-input=false")
}

// With TERRALINK_OFFLINE and a committed cache, Terraform works without
// reaching the schema source.
func TestOfflineWithCommittedCache(t *testing.T) {
	store := foolink.NewStore()
	frozen, _ := foolink.New(store)
	runtimeURL := gatewayFor(t, frozen)
	schemaHost := newMutableSchema(t, frozen)
	files := map[string]string{
		"terralink.hcl": fmt.Sprintf("link \"foo\" {\n  source = %q\n}\n", schemaHost.url),
		"main.tf": `
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}
provider "tl" {
  endpoint = "` + runtimeURL + `"
}
resource "tl_foo_widget" "a" {
  name   = "offline"
  region = "eu-west"
}
`,
	}
	w := newWorkspace(t, files)
	out, err := w.run([]string{"TERRALINK_OFFLINE=1"}, "plan", "-input=false")
	if err == nil || !strings.Contains(strings.Join(strings.Fields(out), " "), "TERRALINK_OFFLINE") {
		t.Fatalf("offline plan without cache should fail clearly:\n%s", out)
	}
	w.mustRun(nil, "validate")
	schemaHost.close()
	w.mustRun([]string{"TERRALINK_OFFLINE=1"}, "apply", "-auto-approve", "-input=false")
	w.mustRun([]string{"TERRALINK_CACHE=readonly"}, "destroy", "-auto-approve", "-input=false")
}

// Destroying a lifecycle.detach_on_delete type warns in the plan that
// the object remains, then succeeds.
func TestDestroyOnlyDetachesWarns(t *testing.T) {
	store := opslink.NewStore()
	frozen, _ := opslink.New(store)
	runtimeURL := gatewayFor(t, frozen)
	schemaHost := newMutableSchema(t, frozen)
	w := newWorkspace(t, map[string]string{
		"terralink.hcl": fmt.Sprintf("link \"ops\" {\n  source = %q\n}\n", schemaHost.url),
		"main.tf": requiredTL + `
provider "tl" {
  endpoint = "` + runtimeURL + `"
}
resource "tl_ops_attachment" "a" {
  target = "shared"
}
resource "tl_ops_profile" "p" {
  name = "plain"
}
resource "tl_ops_mount" "m" {
  name = "one"
  opts = {
    pin   = "p1"
    label = "a"
  }
}
`,
	})
	w.mustRun(nil, "apply", "-auto-approve", "-input=false")
	out := strings.Join(strings.Fields(w.mustRun(nil, "plan", "-destroy", "-input=false")), " ")
	if !strings.Contains(out, "Destroying tl_ops_attachment only detaches it") || !strings.Contains(out, "The object itself remains in Ops Link") {
		t.Fatalf("destroy plan lacks the detach warning:\n%s", out)
	}
	if strings.Contains(out, "Destroying tl_ops_profile") {
		t.Fatalf("warning shown for a type that deletes:\n%s", out)
	}
	mainTF := filepath.Join(w.dir, "main.tf")
	edit := func(old, repl string) {
		t.Helper()
		src, err := os.ReadFile(mainTF)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(src), old) {
			t.Fatalf("main.tf lacks %q", old)
		}
		if err := os.WriteFile(mainTF, []byte(strings.Replace(string(src), old, repl, 1)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	planOut := func() string {
		t.Helper()
		return strings.Join(strings.Fields(strings.ReplaceAll(w.mustRun(nil, "plan", "-no-color", "-input=false"), "│", " ")), " ") // warning boxes wrap lines
	}
	// In-place updates of a detach_on_delete type do not warn: not a name
	// change, and not a change to a nested sibling of a replace_on_change
	// child. The unconfigured zone keeps its prior value, so it does not
	// force replacement either.
	for _, step := range [][2]string{{`name = "one"`, `name = "two"`}, {`label = "a"`, `label = "b"`}} {
		edit(step[0], step[1])
		out = planOut()
		if strings.Contains(out, "Replacing tl_ops_mount") || !strings.Contains(out, "tl_ops_mount.m will be updated in-place") {
			t.Fatalf("in-place update of %s mishandled:\n%s", step[1], out)
		}
	}
	// A real change to the nested replace_on_change child does warn.
	edit(`pin   = "p1"`, `pin   = "p2"`)
	out = planOut()
	if !strings.Contains(out, "Replacing tl_ops_mount only detaches the old object") {
		t.Fatalf("nested replacement lacks the detach warning:\n%s", out)
	}
	edit(`pin   = "p2"`, `pin   = "p1"`)
	// A plan that replaces the attachment warns too: the old object stays.
	edit(`target = "shared"`, `target = "other"`)
	out = planOut()
	if !strings.Contains(out, "Replacing tl_ops_attachment only detaches the old object") || !strings.Contains(out, "which remains in Ops Link") {
		t.Fatalf("replacement plan lacks the detach warning:\n%s", out)
	}
	if strings.Contains(out, "Replacing tl_ops_profile") {
		t.Fatalf("warning shown for a type that deletes:\n%s", out)
	}
	w.mustRun(nil, "destroy", "-auto-approve", "-input=false")
	if exists, attached := store.Attachment("att-shared"); !exists || attached {
		t.Fatalf("after destroy: exists=%v attached=%v", exists, attached)
	}
}

// Changing the type prefix is a refactor, not a replacement: a moved block
// carries state from terralink_foo_widget to tl_foo_widget (the default) through
// MoveState, and the remote object is untouched.
func TestPrefixChangeWithMovedBlock(t *testing.T) {
	requireTerraform(t, 1, 8, "moved blocks across resource types")
	store := foolink.NewStore()
	frozen, _ := foolink.New(store)
	url := gatewayFor(t, frozen)
	hcl := func(prefix string) string {
		return fmt.Sprintf("terralink {\n  version = 1\n  prefix  = %q\n}\n\nlink \"foo\" {\n  source = \"%s/terralink/v1/links/foo/schema\"\n}\n", prefix, url)
	}
	w := newWorkspace(t, map[string]string{
		"terralink.hcl": hcl("terralink"),
		"main.tf": requiredTerralink + fmt.Sprintf(`
provider "terralink" {
  endpoint = %q
}
resource "terralink_foo_widget" "a" {
  name   = "moved"
  region = "eu-west"
}
`, url),
	})
	w.mustRun(nil, "apply", "-auto-approve", "-input=false")
	ids := store.IDs()
	if len(ids) != 1 {
		t.Fatalf("widgets: %v", ids)
	}

	if err := os.WriteFile(filepath.Join(w.dir, "terralink.hcl"), []byte(hcl("tl")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.dir, "main.tf"), []byte(fmt.Sprintf(`
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}
provider "tl" {
  endpoint = %q
}
resource "tl_foo_widget" "a" {
  name   = "moved"
  region = "eu-west"
}
moved {
  from = terralink_foo_widget.a
  to   = tl_foo_widget.a
}
`, url)), 0o600); err != nil {
		t.Fatal(err)
	}
	out := w.mustRun(nil, "plan", "-input=false", "-no-color")
	if !strings.Contains(out, "has moved to tl_foo_widget.a") || !strings.Contains(out, "0 to add, 0 to change, 0 to destroy") {
		t.Fatalf("expected a pure move:\n%s", out)
	}
	w.mustRun(nil, "apply", "-auto-approve", "-input=false")
	if got := strings.TrimSpace(w.mustRun(nil, "state", "list")); got != "tl_foo_widget.a" {
		t.Fatalf("state list = %q", got)
	}
	if now := store.IDs(); len(now) != 1 || now[0] != ids[0] {
		t.Fatalf("remote object changed: before %v after %v", ids, now)
	}
	w.mustRun(nil, "destroy", "-auto-approve", "-input=false")
}

// requireTerraform skips the test on Terraform versions older than
// major.minor.
func requireTerraform(t *testing.T, major, minor int, feature string) {
	t.Helper()
	out, err := exec.Command(terraformBin, "version", "-json").Output()
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Version string `json:"terraform_version"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		t.Fatal(err)
	}
	var gotMajor, gotMinor int
	if _, err := fmt.Sscanf(v.Version, "%d.%d", &gotMajor, &gotMinor); err != nil {
		t.Fatalf("parsing terraform version %q: %v", v.Version, err)
	}
	if gotMajor < major || (gotMajor == major && gotMinor < minor) {
		t.Skipf("%s needs Terraform >= %d.%d; have %s", feature, major, minor, v.Version)
	}
}
