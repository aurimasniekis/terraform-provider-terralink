package protocol

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// Every wire type is described in the OpenAPI document with exactly its
// JSON fields, and required fields match non-omitempty ones.
func TestOpenAPIMatchesTypes(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Required   []string                   `json:"required"`
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	types := []any{Contract{}, Discovery{}, DiscoveryLink{}, DiscoveryVersion{}, HandshakeRequest{}, HandshakeResponse{},
		ResourceRequest{}, ResourceResponse{}, Operation{}, DataSourceRequest{}, DataSourceResponse{}, Diagnostic{}, ErrorResponse{}}
	if len(types) != len(doc.Components.Schemas) {
		t.Errorf("%d types checked, %d schemas documented", len(types), len(doc.Components.Schemas))
	}
	for _, v := range types {
		rt := reflect.TypeOf(v)
		s, ok := doc.Components.Schemas[rt.Name()]
		if !ok {
			t.Errorf("%s is not documented", rt.Name())
			continue
		}
		var fields, required, documented []string
		for i := range rt.NumField() {
			name, opts, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			fields = append(fields, name)
			if !strings.Contains(opts, "omitempty") {
				required = append(required, name)
			}
		}
		for k := range s.Properties {
			documented = append(documented, k)
		}
		sort.Strings(fields)
		sort.Strings(documented)
		sort.Strings(required)
		req := slices.Clone(s.Required)
		sort.Strings(req)
		if !slices.Equal(fields, documented) {
			t.Errorf("%s: fields %v, documented %v", rt.Name(), fields, documented)
		}
		if !slices.Equal(required, req) {
			t.Errorf("%s: required %v, documented %v", rt.Name(), required, req)
		}
	}
}
