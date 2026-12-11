package schema

// Documentation members are not part of a contract (ADR 0013). They are
// removed by position, so an attribute named "description" is kept and only
// the member "description" of an attribute object is removed.
var (
	linkDocMembers      = []string{"name", "summary", "description_md", "homepage", "support", "auth_notes_md", "runtime_hint"}
	typeDocMembers      = []string{"docs", "deprecation"}
	attributeDocMembers = []string{"description", "description_md", "example", "deprecation"}
	removedDocMembers   = []string{"message", "since"}
)

// ContractForm returns the canonical form of the contract part of a JSON
// document: the document without its documentation members. The contract
// digest is the SHA-256 of these bytes. Input that is not a schema document
// is returned in its plain canonical form.
func ContractForm(data []byte) ([]byte, error) {
	v, err := decodeStrict(data)
	if err != nil {
		return nil, err
	}
	stripDocMembers(v)
	return canonicalBytes(v)
}

// stripDocMembers removes the documentation members of a decoded schema document
// in place.
func stripDocMembers(v any) {
	doc, ok := v.(map[string]any)
	if !ok {
		return
	}
	if l, ok := doc["link"].(map[string]any); ok {
		deleteMembers(l, linkDocMembers)
	}
	for _, key := range []string{"resources", "data_sources"} {
		types, _ := doc[key].(map[string]any)
		for _, t := range types {
			td, ok := t.(map[string]any)
			if !ok {
				continue
			}
			deleteMembers(td, typeDocMembers)
			if id, ok := td["identity"].(map[string]any); ok {
				delete(id, "import_id_description")
			}
			if rm, ok := td["removed"].(map[string]any); ok {
				deleteMembers(rm, removedDocMembers)
			}
			stripAttributeDocs(td["attributes"])
		}
	}
}

func stripAttributeDocs(attrs any) {
	m, _ := attrs.(map[string]any)
	for _, a := range m {
		am, ok := a.(map[string]any)
		if !ok {
			continue
		}
		deleteMembers(am, attributeDocMembers)
		if vs, ok := am["validators"].(map[string]any); ok {
			delete(vs, "one_of_docs")
		}
		stripAttributeDocs(am["attributes"])
	}
}

func deleteMembers(m map[string]any, names []string) {
	for _, n := range names {
		delete(m, n)
	}
}
