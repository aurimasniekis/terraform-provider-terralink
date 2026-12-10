package gateway_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/internal/testlink"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/link"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

type openAPIParam struct {
	Name   string `json:"name"`
	In     string `json:"in"`
	Schema struct {
		Enum []string `json:"enum"`
	} `json:"schema"`
}

// Every documented route is served by the gateway, and every operation
// the gateway serves is documented.
func TestOpenAPIRoutesAreServed(t *testing.T) {
	var doc struct {
		Paths map[string]map[string]struct {
			Parameters []openAPIParam `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(protocol.OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	f := frozen(t, "1.0.0", testlink.NewStore())
	h := gateway.MustNew([]*link.Frozen{f})
	var documentedOps []string
	for tmpl, methods := range doc.Paths {
		for method, op := range methods {
			values := map[string][]string{"link": {"foo"}, "type": {"widget"}, "digest": {f.Digest()}}
			for _, p := range op.Parameters {
				if p.Name == "operation" {
					values["operation"] = p.Schema.Enum
					documentedOps = append(documentedOps, p.Schema.Enum...)
				}
			}
			for _, path := range expand(tmpl, values) {
				res, body := do(t, h, strings.ToUpper(method), path, map[string]any{})
				if res.StatusCode == http.StatusNotFound && strings.Contains(string(body), "Not a TerraLink route") ||
					res.StatusCode == http.StatusMethodNotAllowed {
					t.Errorf("%s %s is documented but not served: %d %s", method, path, res.StatusCode, body)
				}
			}
		}
	}
	served := []string{protocol.OpCreate, protocol.OpRead, protocol.OpUpdate, protocol.OpDelete, protocol.OpImport, protocol.OpPoll, protocol.OpLookup}
	sort.Strings(served)
	sort.Strings(documentedOps)
	if !slices.Equal(served, documentedOps) {
		t.Errorf("served operations %v, documented %v", served, documentedOps)
	}
	// And an undocumented operation is not served.
	res, _ := do(t, h, http.MethodPost, "/terralink/v1/links/foo/resources/widget/frobnicate", map[string]any{})
	if res.StatusCode != http.StatusNotFound && res.StatusCode != http.StatusBadRequest {
		t.Errorf("undocumented operation answered %d", res.StatusCode)
	}
}

func expand(tmpl string, values map[string][]string) []string {
	out := []string{tmpl}
	for name, vals := range values {
		var next []string
		for _, p := range out {
			if !strings.Contains(p, "{"+name+"}") {
				next = append(next, p)
				continue
			}
			for _, v := range vals {
				next = append(next, strings.ReplaceAll(p, "{"+name+"}", v))
			}
		}
		out = next
	}
	return out
}
