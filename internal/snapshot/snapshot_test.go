package snapshot_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/cache"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// schemaHost serves a Link schema whose version can be switched at runtime,
// simulating a mutable URL (branch, moving tag, CDN "latest").
type schemaHost struct {
	mu      sync.Mutex
	body    []byte
	fails   bool
	hits    atomic.Int64
	headers chan http.Header
	srv     *httptest.Server
}

func frozenVersion(t *testing.T, version string) *link.Frozen {
	t.Helper()
	store := foolink.NewStore()
	l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: version})
	_ = l.Resource("widget", foolink.WidgetResource(), store)
	_ = l.DataSource("widget", foolink.WidgetDataSource(), foolink.Lookup{Store: store})
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func newSchemaHost(t *testing.T, f *link.Frozen) *schemaHost {
	h := &schemaHost{body: f.Pretty(), headers: make(chan http.Header, 64)}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.hits.Add(1)
		select {
		case h.headers <- r.Header.Clone():
		default:
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.fails {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write(h.body)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h *schemaHost) set(f *link.Frozen) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.body = f.Pretty()
}

func (h *schemaHost) down(v bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fails = v
}

type env map[string]string

func (e env) get(k string) string { return e[k] }

func project(t *testing.T, hcl string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "terralink.hcl"), []byte(hcl), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func load(t *testing.T, dir string, e env) (*snapshot.Snapshot, error) {
	t.Helper()
	return snapshot.Load(context.Background(), snapshot.Options{Cwd: dir, Getenv: e.get})
}

func mustLoad(t *testing.T, dir string, e env) *snapshot.Snapshot {
	t.Helper()
	s, err := load(t, dir, e)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return s
}

func digestOf(t *testing.T, s *snapshot.Snapshot) string {
	t.Helper()
	l, ok := s.Link("foo")
	if !ok {
		t.Fatal("link foo missing")
	}
	return l.Digest()
}

func TestNoConfigMeansNoLinks(t *testing.T) {
	s := mustLoad(t, t.TempDir(), env{})
	if len(s.LinkIDs()) != 0 || len(s.Warnings()) != 1 {
		t.Fatalf("ids=%v warnings=%v", s.LinkIDs(), s.Warnings())
	}
}

func TestCacheHitMakesNoNetworkCalls(t *testing.T) {
	v1 := frozenVersion(t, "1.0.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`link "foo" { source = "%s/foo.json" }`, host.srv.URL))

	first := mustLoad(t, dir, env{})
	if host.hits.Load() != 1 {
		t.Fatalf("first load fetched %d times", host.hits.Load())
	}
	l, _ := first.Link("foo")
	if l.Origin() != snapshot.OriginFetched || digestOf(t, first) != v1.Digest() {
		t.Fatalf("origin %s digest %s", l.Origin(), digestOf(t, first))
	}
	if !strings.Contains(joinWarnings(first.Warnings()), "not pinned") {
		t.Fatal("expected unpinned warning")
	}
	if _, err := os.Stat(filepath.Join(dir, cache.FileName)); err != nil {
		t.Fatalf("cache not written: %v", err)
	}

	host.down(true) // even an outage does not matter on a cache hit
	for i := 0; i < 3; i++ {
		s := mustLoad(t, dir, env{})
		l, _ := s.Link("foo")
		if l.Origin() != snapshot.OriginCache || digestOf(t, s) != v1.Digest() {
			t.Fatalf("load %d: origin %s", i, l.Origin())
		}
	}
	if host.hits.Load() != 1 {
		t.Fatalf("cache hits used the network: %d fetches", host.hits.Load())
	}
}

// A mutable source changing after initialization changes neither the
// running snapshot nor later processes, until an explicit refresh.
func TestRemoteChangeRequiresExplicitRefresh(t *testing.T) {
	v1, v2 := frozenVersion(t, "1.0.0"), frozenVersion(t, "1.1.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`link "foo" { source = "%s/foo.json" }`, host.srv.URL))

	running := mustLoad(t, dir, env{})
	host.set(v2)

	if digestOf(t, running) != v1.Digest() {
		t.Fatal("running snapshot changed")
	}
	next := mustLoad(t, dir, env{})
	if digestOf(t, next) != v1.Digest() {
		t.Fatal("a new process silently adopted the changed remote schema")
	}
	refreshed := mustLoad(t, dir, env{snapshot.EnvRefresh: "foo"})
	if digestOf(t, refreshed) != v2.Digest() {
		t.Fatal("explicit refresh did not adopt the new schema")
	}
	if digestOf(t, running) != v1.Digest() || digestOf(t, next) != v1.Digest() {
		t.Fatal("refresh mutated an existing snapshot")
	}
	after := mustLoad(t, dir, env{})
	if digestOf(t, after) != v2.Digest() {
		t.Fatal("refresh was not recorded in the cache")
	}
}

func TestLocalEditsAfterInitDoNotAffectSnapshot(t *testing.T) {
	v1, v2 := frozenVersion(t, "1.0.0"), frozenVersion(t, "1.1.0")
	dir := t.TempDir()
	schemaPath := filepath.Join(dir, "foo.json")
	if err := v1.ExportFile(schemaPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terralink.hcl"), []byte(`link "foo" { source = "./foo.json" }`), 0o600); err != nil {
		t.Fatal(err)
	}
	s := mustLoad(t, dir, env{})
	l, _ := s.Link("foo")
	docBefore := l.Document()

	if err := v2.ExportFile(schemaPath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "terralink.hcl"), []byte(`link "bar" { source = "./foo.json" }`), 0o600); err != nil {
		t.Fatal(err)
	}
	if digestOf(t, s) != v1.Digest() || len(s.LinkIDs()) != 1 {
		t.Fatal("snapshot changed after local edits")
	}
	// Returned documents are copies.
	docBefore.Resources["widget"].Attributes["name"].Required = false
	if d := l.Document(); !d.Resources["widget"].Attributes["name"].Required {
		t.Fatal("Document() exposed mutable internals")
	}
}

func TestCacheFileEditsAfterInitDoNotAffectSnapshot(t *testing.T) {
	v1 := frozenVersion(t, "1.0.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`link "foo" { source = "%s/foo.json" }`, host.srv.URL))
	s := mustLoad(t, dir, env{})
	if err := os.WriteFile(filepath.Join(dir, cache.FileName), []byte("garbage"), 0o644); err != nil {
		t.Fatal(err)
	}
	if digestOf(t, s) != v1.Digest() {
		t.Fatal("snapshot changed after cache edit")
	}
}

func TestPinnedDigest(t *testing.T) {
	v1, v2 := frozenVersion(t, "1.0.0"), frozenVersion(t, "1.1.0")
	host := newSchemaHost(t, v2)
	dir := project(t, fmt.Sprintf(`link "foo" {
  source = "%s/foo.json"
  digest = %q
}`, host.srv.URL, v1.Digest()))
	_, err := load(t, dir, env{})
	if err == nil || !strings.Contains(err.Error(), "pins "+v1.Digest()) {
		t.Fatalf("expected pin mismatch, got %v", err)
	}
	host.set(v1)
	s := mustLoad(t, dir, env{})
	if digestOf(t, s) != v1.Digest() || len(s.Warnings()) != 0 {
		t.Fatalf("pinned load: %s %v", digestOf(t, s), s.Warnings())
	}
}

func TestOfflineAndReadonlyModes(t *testing.T) {
	v1 := frozenVersion(t, "1.0.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`link "foo" { source = "%s/foo.json" }`, host.srv.URL))

	if _, err := load(t, dir, env{snapshot.EnvOffline: "1"}); err == nil || !strings.Contains(err.Error(), snapshot.EnvOffline) {
		t.Fatalf("offline miss: %v", err)
	}
	if _, err := load(t, dir, env{snapshot.EnvCacheMode: "readonly"}); err == nil || !strings.Contains(err.Error(), "readonly") {
		t.Fatalf("readonly miss: %v", err)
	}
	if host.hits.Load() != 0 {
		t.Fatal("offline/readonly used the network")
	}
	mustLoad(t, dir, env{})
	host.down(true)
	s := mustLoad(t, dir, env{snapshot.EnvOffline: "1"})
	if digestOf(t, s) != v1.Digest() {
		t.Fatal("offline load returned a different contract")
	}
	mustLoad(t, dir, env{snapshot.EnvCacheMode: "readonly"})
}

func TestCorruptCache(t *testing.T) {
	v1 := frozenVersion(t, "1.0.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`link "foo" { source = "%s/foo.json" }`, host.srv.URL))
	mustLoad(t, dir, env{})
	cachePath := filepath.Join(dir, cache.FileName)

	// Documentation is not part of the contract (ADR 0013): editing it
	// keeps the digest, and the edited text is used.
	b, _ := os.ReadFile(cachePath)
	docsOnly := strings.Replace(string(b), `"Display name, unique per region."`, `"edited"`, 1)
	if docsOnly == string(b) {
		t.Fatal("documentation target not found")
	}
	if err := os.WriteFile(cachePath, []byte(docsOnly), 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := load(t, dir, env{snapshot.EnvOffline: "1"}); err != nil || digestOf(t, s) != v1.Digest() {
		t.Fatalf("offline with documentation-only edit: %v", err)
	}

	// Tamper with the contract: the digest no longer matches.
	tampered := regexp.MustCompile(`("sensitive"\s*:\s*)true`).ReplaceAllString(docsOnly, "${1}false")
	if tampered == docsOnly {
		t.Fatal("tamper target not found")
	}
	if err := os.WriteFile(cachePath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(t, dir, env{snapshot.EnvOffline: "1"}); err == nil || !strings.Contains(err.Error(), "does not match recorded digest") {
		t.Fatalf("offline with tampered cache: %v", err)
	}
	s := mustLoad(t, dir, env{})
	if digestOf(t, s) != v1.Digest() || !strings.Contains(joinWarnings(s.Warnings()), "re-fetching") {
		t.Fatalf("tampered entry not re-fetched: %v", s.Warnings())
	}

	if err := os.WriteFile(cachePath, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(t, dir, env{snapshot.EnvCacheMode: "readonly"}); err == nil {
		t.Fatal("readonly accepted an unreadable cache")
	}
	s = mustLoad(t, dir, env{})
	if digestOf(t, s) != v1.Digest() {
		t.Fatal("cache was not rebuilt")
	}
	if _, err := cache.Read(cachePath); err != nil {
		t.Fatalf("rebuilt cache unreadable: %v", err)
	}
}

func TestPartialFailurePublishesNothing(t *testing.T) {
	v1 := frozenVersion(t, "1.0.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`
link "foo" { source = "%s/foo.json" }
link "bar" { source = "./missing.json" }
`, host.srv.URL))
	s, err := load(t, dir, env{})
	if err == nil || s != nil {
		t.Fatalf("expected failure without snapshot, got %v %v", s, err)
	}
}

func TestLinkIDMustMatchDocument(t *testing.T) {
	host := newSchemaHost(t, frozenVersion(t, "1.0.0"))
	dir := project(t, fmt.Sprintf(`link "other" { source = "%s/foo.json" }`, host.srv.URL))
	if _, err := load(t, dir, env{}); err == nil || !strings.Contains(err.Error(), "must match") {
		t.Fatalf("expected id mismatch, got %v", err)
	}
}

// Many concurrent "provider processes" resolving a source that changes
// while they run must all agree on one contract.
func TestConcurrentLoadsAgree(t *testing.T) {
	v1, v2 := frozenVersion(t, "1.0.0"), frozenVersion(t, "1.1.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`link "foo" { source = "%s/foo.json" }`, host.srv.URL))

	var wg sync.WaitGroup
	digests := make(chan string, 16)
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			if i == 8 {
				host.set(v2)
			}
			s, err := snapshot.Load(context.Background(), snapshot.Options{Cwd: dir, Getenv: env{}.get})
			if err != nil {
				t.Error(err)
				return
			}
			l, _ := s.Link("foo")
			digests <- l.Digest()
		}(i)
	}
	close(start)
	wg.Wait()
	close(digests)
	seen := map[string]bool{}
	for d := range digests {
		seen[d] = true
	}
	if len(seen) != 1 {
		t.Fatalf("concurrent loads resolved different contracts: %v", seen)
	}
	if _, err := cache.Read(filepath.Join(dir, cache.FileName)); err != nil {
		t.Fatalf("cache corrupted by concurrent writers: %v", err)
	}
}

func TestSchemaFetchHeadersStayOnOrigin(t *testing.T) {
	v1 := frozenVersion(t, "1.0.0")
	target := newSchemaHost(t, v1)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer schema-secret" || r.Header.Get("X-Api-Key") != "k" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, target.srv.URL+"/foo.json", http.StatusFound)
	}))
	t.Cleanup(origin.Close)
	dir := project(t, fmt.Sprintf(`link "foo" {
  source  = "%s/foo.json"
  headers = {
    Authorization = "Bearer ${env("SCHEMA_TOKEN")}"
    X-Api-Key     = "k"
  }
}`, origin.URL))
	if _, err := load(t, dir, env{}); err == nil || !strings.Contains(err.Error(), "SCHEMA_TOKEN") {
		t.Fatalf("missing env var should fail: %v", err)
	}
	mustLoad(t, dir, env{"SCHEMA_TOKEN": "schema-secret"})
	h := <-target.headers
	if h.Get("Authorization") != "" || h.Get("X-Api-Key") != "" {
		t.Fatalf("credentials forwarded to another origin: %v", h)
	}
	cached, _ := os.ReadFile(filepath.Join(dir, cache.FileName))
	if strings.Contains(string(cached), "schema-secret") {
		t.Fatal("credential written to cache")
	}
	// A cache hit does not need the credential at all.
	mustLoad(t, dir, env{})
}

func joinWarnings(ws []snapshot.Warning) string {
	var b strings.Builder
	for _, w := range ws {
		b.WriteString(w.String() + "\n")
	}
	return b.String()
}

// A pinned Link cannot be swapped by rewriting .terralink.cache
// consistently (document and digest together), for example in a pull
// request: the pin is checked on every cache hit.
func TestPinHoldsAgainstConsistentlyRewrittenCache(t *testing.T) {
	v1, v2 := frozenVersion(t, "1.0.0"), frozenVersion(t, "2.0.0")
	host := newSchemaHost(t, v1)
	dir := project(t, fmt.Sprintf(`link "foo" {
  source = "%s/foo.json"
  digest = %q
}`, host.srv.URL, v1.Digest()))
	mustLoad(t, dir, env{})
	cachePath := filepath.Join(dir, cache.FileName)

	cf, err := cache.Read(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	p, err := schema.Parse(v2.Pretty())
	if err != nil {
		t.Fatal(err)
	}
	e := cf.Links["foo"]
	cf.Put("foo", e.Source, e.Fingerprint, p) // same fingerprint, other contract
	if err := cache.Write(cachePath, cf); err != nil {
		t.Fatal(err)
	}
	if _, err := load(t, dir, env{snapshot.EnvOffline: "1"}); err == nil || !strings.Contains(err.Error(), "pins") {
		t.Fatalf("offline load accepted a cache entry that contradicts the pin: %v", err)
	}
	s := mustLoad(t, dir, env{})
	if digestOf(t, s) != v1.Digest() {
		t.Fatalf("snapshot uses %s, want the pinned %s", digestOf(t, s), v1.Digest())
	}
}
