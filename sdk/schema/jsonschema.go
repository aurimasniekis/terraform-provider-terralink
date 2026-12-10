package schema

import _ "embed"

//go:embed terralink.schema.v1.json
var jsonSchemaV1 []byte

// JSONSchema returns the JSON Schema (draft 2020-12) describing the
// structure of terralink.schema/v1 documents, for editors and non-Go
// tooling. It does not express every semantic rule; Validate does.
func JSONSchema() []byte { return append([]byte(nil), jsonSchemaV1...) }
