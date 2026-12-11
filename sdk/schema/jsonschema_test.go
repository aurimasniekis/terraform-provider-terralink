package schema

import (
	"encoding/json"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestJSONSchemaMatchesGoTypes fails when a field is added to or removed
// from the Go model without updating the published JSON Schema.
func TestJSONSchemaMatchesGoTypes(t *testing.T) {
	var js struct {
		Defs map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(JSONSchema(), &js); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []any{Document{}, LinkInfo{}, Support{}, ProtocolInfo{}, Docs{}, Example{}, Note{}, Deprecation{},
		Resource{}, Removed{}, Identity{}, Lifecycle{}, DataSource{}, Migration{}, MigrationOp{}, RenameOp{}, DropOp{},
		SetDefaultOp{}, TypeSpec{}, Attribute{}, KeepPrior{}, Validators{}} {
		rt := reflect.TypeOf(typ)
		def, ok := js.Defs[rt.Name()]
		if !ok {
			t.Errorf("JSON Schema has no $defs/%s", rt.Name())
			continue
		}
		var goFields, jsFields []string
		for i := range rt.NumField() {
			name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
			if name != "" && name != "-" {
				goFields = append(goFields, name)
			}
		}
		for name := range def.Properties {
			jsFields = append(jsFields, name)
		}
		sort.Strings(goFields)
		sort.Strings(jsFields)
		if !slices.Equal(goFields, jsFields) {
			t.Errorf("%s: Go fields %v, JSON Schema properties %v", rt.Name(), goFields, jsFields)
		}
	}
}

func TestJSONSchemaIsCanonicalizable(t *testing.T) {
	if _, _, err := CanonicalJSON(JSONSchema()); err != nil {
		t.Fatal(err)
	}
}
