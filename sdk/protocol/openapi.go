package protocol

import _ "embed"

//go:embed openapi.v1.json
var openAPI []byte

// OpenAPI returns the OpenAPI 3.1 description of protocol v1.
func OpenAPI() []byte { return append([]byte(nil), openAPI...) }
