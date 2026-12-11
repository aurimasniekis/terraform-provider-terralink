package link_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// rewriter returns the planned state after applying a JSON rewrite.
type rewriter struct {
	echo
	rewrite func(map[string]any)
}

func (r rewriter) result(planned json.RawMessage) (any, error) {
	var m map[string]any
	if err := json.Unmarshal(planned, &m); err != nil {
		return nil, err
	}
	r.rewrite(m)
	return m, nil
}

func (r rewriter) Create(_ context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
	m, err := r.result(req.Planned.JSON())
	if err != nil {
		return nil, err
	}
	return &link.CreateResponse{State: m}, nil
}

func violationFixture(t *testing.T, rewrite func(map[string]any)) (*link.Frozen, protocol.Contract) {
	t.Helper()
	l := link.New(link.Info{ID: "t", Name: "T", Version: "1.0.0"})
	str := &schema.TypeSpec{Type: schema.TypeString}
	if err := l.Resource("thing", schema.Resource{
		Identity: schema.Identity{Attributes: []string{"n"}},
		Attributes: map[string]*schema.Attribute{
			"n":      {Type: schema.TypeString, Required: true},
			"secret": {Type: schema.TypeString, Optional: true, Sensitive: true},
			"wo":     {Type: schema.TypeString, Optional: true, WriteOnly: true},
			"tags":   {Type: schema.TypeMap, Element: str, Optional: true},
			"smap":   {Type: schema.TypeMap, Element: str, Optional: true, Sensitive: true},
			"list":   {Type: schema.TypeList, Element: str, Optional: true},
			"rules": {Type: schema.TypeNested, Nesting: schema.NestingList, Optional: true, Attributes: map[string]*schema.Attribute{
				"name":     {Type: schema.TypeString, Required: true},
				"priority": {Type: schema.TypeString, Optional: true},
				"token":    {Type: schema.TypeString, Optional: true, Sensitive: true},
			}},
			"grants": {Type: schema.TypeNested, Nesting: schema.NestingSet, Optional: true, Attributes: map[string]*schema.Attribute{
				"name": {Type: schema.TypeString, Required: true},
				"key":  {Type: schema.TypeString, Optional: true, Sensitive: true},
			}},
		},
	}, rewriter{rewrite: rewrite}); err != nil {
		t.Fatal(err)
	}
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	return f, protocol.Contract{Link: "t", Version: "1.0.0", Digest: f.Digest()}
}

func serveCreate(f *link.Frozen, c protocol.Contract, planned string, unknown ...string) error {
	_, err := f.ServeResource(context.Background(), "thing", protocol.OpCreate, &protocol.ResourceRequest{
		Protocol: protocol.Version, Contract: c, Config: json.RawMessage(planned), Planned: json.RawMessage(planned), UnknownPaths: unknown})
	return err
}

func asViolation(t *testing.T, err error) *link.Error {
	t.Helper()
	var le *link.Error
	if !errors.As(err, &le) || le.Code != protocol.CodeContractViolation {
		t.Fatalf("got %v, want contract_violation", err)
	}
	return le
}

const basePlan = `{"n":"a","secret":null,"wo":null,"tags":null,"smap":null,"list":null,"rules":[{"name":"r0","priority":null,"token":null},{"name":"r1","priority":"low","token":null}]}`

func TestNestedMismatchReportsPointerAndValues(t *testing.T) {
	f, c := violationFixture(t, func(m map[string]any) {
		m["rules"].([]any)[0].(map[string]any)["priority"] = "high"
	})
	le := asViolation(t, serveCreate(f, c, basePlan))
	if le.Path != "/rules/0/priority" {
		t.Errorf("path = %q", le.Path)
	}
	if le.Detail != `planned null, returned "high"` {
		t.Errorf("detail = %q", le.Detail)
	}
	if !strings.Contains(le.Summary, `create handler for "thing" changed a planned value`) {
		t.Errorf("summary = %q", le.Summary)
	}
	d, pe := link.AsProtocolError(le)
	if d.Code != protocol.CodeContractViolation || d.Path != "/rules/0/priority" || protocol.StatusForCode(pe.Code) != 500 {
		t.Errorf("diagnostic = %+v, error = %+v", d, pe)
	}
	if protocol.Retryable(protocol.CodeContractViolation) {
		t.Error("contract_violation must not be retried")
	}
}

func TestMismatchLongValuesAreNotTruncatedAtLeaves(t *testing.T) {
	long := strings.Repeat("x", 600)
	f, c := violationFixture(t, func(m map[string]any) { m["n"] = long + "y" })
	le := asViolation(t, serveCreate(f, c, strings.Replace(basePlan, `"n":"a"`, `"n":"`+long+`"`, 1)))
	if le.Path != "/n" || !strings.Contains(le.Detail, `returned "`+long+`y"`) || !strings.Contains(le.Detail, `planned "`+long+`"`) {
		t.Errorf("leaf values were truncated: %q (path %q)", le.Detail, le.Path)
	}
}

func TestCollectionMismatchIsCapped(t *testing.T) {
	var items []string
	for i := 0; i < 400; i++ {
		items = append(items, `"item-`+strings.Repeat("z", 20)+`"`)
	}
	plan := strings.Replace(basePlan, `"list":null`, `"list":[`+strings.Join(items, ",")+`]`, 1)
	f, c := violationFixture(t, func(m map[string]any) { m["list"] = []any{"short"} })
	le := asViolation(t, serveCreate(f, c, plan))
	if le.Path != "/list" || !strings.Contains(le.Detail, "(truncated, ") || len(le.Detail) > 5000 {
		t.Errorf("detail = %.200q... (%d bytes, path %q)", le.Detail, len(le.Detail), le.Path)
	}
}

func TestMapKeyMismatch(t *testing.T) {
	f, c := violationFixture(t, func(m map[string]any) { m["tags"] = map[string]any{"a/b": "2"} })
	le := asViolation(t, serveCreate(f, c, strings.Replace(basePlan, `"tags":null`, `"tags":{"a/b":"1"}`, 1)))
	if le.Path != "/tags/a~1b" || le.Detail != `planned "1", returned "2"` {
		t.Errorf("path %q detail %q", le.Path, le.Detail)
	}
}

func TestSensitiveAndWriteOnlyValuesAreNeverPrinted(t *testing.T) {
	const canary = "canary-value-123"
	f, c := violationFixture(t, func(m map[string]any) {
		m["secret"] = canary + "-returned"
		m["wo"] = canary + "-wo"
	})
	plan := strings.Replace(basePlan, `"secret":null`, `"secret":"`+canary+`"`, 1)
	plan = strings.Replace(plan, `"wo":null`, `"wo":"`+canary+`-wo"`, 1)
	le := asViolation(t, serveCreate(f, c, plan))
	if le.Path != "/secret" || le.Detail != "planned (sensitive value), returned (sensitive value)" {
		t.Errorf("path %q detail %q", le.Path, le.Detail)
	}
	if strings.Contains(le.Error(), canary) {
		t.Errorf("sensitive value leaked: %v", le)
	}

	// A sensitive nested attribute is redacted too, and a changed
	// write-only value alone is not reported (it is never stored).
	f, c = violationFixture(t, func(m map[string]any) {
		m["wo"] = "other"
		m["rules"].([]any)[1].(map[string]any)["token"] = canary
	})
	plan = strings.Replace(basePlan, `"wo":null`, `"wo":"x"`, 1)
	le = asViolation(t, serveCreate(f, c, plan))
	if le.Path != "/rules/1/token" || le.Detail != "planned null, returned (sensitive value)" || strings.Contains(le.Error(), canary) {
		t.Errorf("path %q detail %q", le.Path, le.Detail)
	}
}

// A map key under a sensitive attribute can be a secret: the violation is
// reported at the attribute, never at the key.
func TestSensitiveMapKeysNeverReachThePointer(t *testing.T) {
	const canary = "canary-key-9f3a"
	for name, c := range map[string]struct{ planned, returned map[string]any }{
		"key added":   {map[string]any{"a": "1"}, map[string]any{"a": "1", canary: "2"}},
		"key dropped": {map[string]any{"a": "1", canary: "2"}, map[string]any{"a": "1"}},
		"value":       {map[string]any{canary: "1"}, map[string]any{canary: "2"}},
	} {
		f, cn := violationFixture(t, func(m map[string]any) { m["smap"] = c.returned })
		pj, _ := json.Marshal(c.planned)
		plan := strings.Replace(basePlan, `"smap":null`, `"smap":`+string(pj), 1)
		le := asViolation(t, serveCreate(f, cn, plan))
		if le.Path != "/smap" || le.Detail != "planned (sensitive value), returned (sensitive value)" || strings.Contains(le.Error(), canary) {
			t.Errorf("%s: path %q detail %q", name, le.Path, le.Detail)
		}
	}
}

func TestUnknownNestedElementsAreSkipped(t *testing.T) {
	f, c := violationFixture(t, func(m map[string]any) {
		m["rules"].([]any)[0].(map[string]any)["priority"] = "computed"
	})
	if err := serveCreate(f, c, basePlan, "/rules/0/priority"); err != nil {
		t.Fatalf("unknown planned element rejected: %v", err)
	}
}

func TestInvalidResultStateIsContractViolation(t *testing.T) {
	f, c := violationFixture(t, func(m map[string]any) { m["nope"] = 1 })
	le := asViolation(t, serveCreate(f, c, basePlan))
	if !strings.Contains(le.Summary, "invalid state") {
		t.Errorf("summary = %q", le.Summary)
	}
}

// A whole collection differing must not print sensitive fields nested in it.
func TestCollectionDifferenceRedactsNestedSensitiveValues(t *testing.T) {
	const canary = "canary-nested-9d41"
	check := func(name string, le *link.Error, wantPath string) {
		t.Helper()
		if strings.Contains(le.Error(), canary) || strings.Contains(le.Detail, canary) {
			t.Errorf("%s: sensitive value leaked: %q", name, le.Detail)
		}
		if le.Path != wantPath || !strings.Contains(le.Detail, sensitiveMarker) {
			t.Errorf("%s: path %q detail %q", name, le.Path, le.Detail)
		}
	}

	// rules[0] holds a sensitive token and the handler drops rules[1].
	f, c := violationFixture(t, func(m map[string]any) { m["rules"] = m["rules"].([]any)[:1] })
	plan := strings.Replace(basePlan, `"token":null},{"name":"r1"`, `"token":"`+canary+`"},{"name":"r1"`, 1)
	if !strings.Contains(plan, canary) {
		t.Fatal("canary not planted")
	}
	check("dropped element", asViolation(t, serveCreate(f, c, plan)), "/rules")

	// A nested set differs: the whole set is compared and printed.
	f, c = violationFixture(t, func(m map[string]any) {
		m["grants"] = []any{map[string]any{"name": "g", "key": canary + "-other"}}
	})
	plan = strings.Replace(basePlan, `"rules"`, `"grants":[{"name":"g","key":"`+canary+`"}],"rules"`, 1)
	le := asViolation(t, serveCreate(f, c, plan))
	check("nested set", le, "/grants")
	if !strings.Contains(le.Detail, `"name":"g"`) {
		t.Errorf("non-sensitive fields should stay visible: %q", le.Detail)
	}
}

const sensitiveMarker = "(sensitive value)"

// nilDataSource returns neither a state nor an error.
type nilDataSource struct{}

func (nilDataSource) Read(context.Context, *link.DataSourceReadRequest) (*link.DataSourceReadResponse, error) {
	return nil, nil
}

func TestDataSourceNoResponseIsContractViolation(t *testing.T) {
	l := link.New(link.Info{ID: "t", Name: "T", Version: "1.0.0"})
	def := schema.DataSource{Attributes: map[string]*schema.Attribute{"n": {Type: schema.TypeString, Required: true}}}
	if err := l.DataSource("thing", def, nilDataSource{}); err != nil {
		t.Fatal(err)
	}
	f, err := l.Freeze()
	if err != nil {
		t.Fatal(err)
	}
	c := protocol.Contract{Link: "t", Version: "1.0.0", Digest: f.Digest()}
	_, err = f.ServeDataSource(context.Background(), "thing", &protocol.DataSourceRequest{
		Protocol: protocol.Version, Contract: c, Config: json.RawMessage(`{"n":"a"}`)})
	le := asViolation(t, err)
	if !strings.Contains(le.Summary, "data source handler returned no response") {
		t.Errorf("summary = %q", le.Summary)
	}
	d, pe := link.AsProtocolError(le)
	if d.Code != protocol.CodeContractViolation || protocol.StatusForCode(pe.Code) != 500 {
		t.Errorf("diagnostic = %+v, error = %+v", d, pe)
	}
	if protocol.Retryable(protocol.CodeContractViolation) {
		t.Error("contract_violation must not be retried")
	}
}
