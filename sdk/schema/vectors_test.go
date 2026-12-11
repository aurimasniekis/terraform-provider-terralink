package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestCanonicalVectors checks the published cross-implementation vectors.
// Canonical and contract forms were written by hand from RFC 8785 and
// ADR 0013, and digests computed independently of this package.
func TestCanonicalVectors(t *testing.T) {
	var file struct {
		Vectors []struct {
			Name, Input, Canonical, Contract, Digest, Error string
		} `json:"vectors"`
	}
	if err := json.Unmarshal(mustRead(t, "testdata/canonical-vectors.json"), &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Vectors) == 0 {
		t.Fatal("no vectors")
	}
	for _, v := range file.Vectors {
		got, digest, err := CanonicalJSON([]byte(v.Input))
		if v.Error != "" {
			if err == nil || !strings.Contains(err.Error(), v.Error) {
				t.Errorf("%s: error = %v, want containing %q", v.Name, err, v.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", v.Name, err)
			continue
		}
		if string(got) != v.Canonical || digest != v.Digest {
			t.Errorf("%s:\n got  %q %s\n want %q %s", v.Name, got, digest, v.Canonical, v.Digest)
		}
		wantContract := v.Contract
		if wantContract == "" {
			wantContract = v.Canonical
		}
		contract, err := ContractForm([]byte(v.Input))
		if err != nil || string(contract) != wantContract {
			t.Errorf("%s: contract form\n got  %q (%v)\n want %q", v.Name, contract, err, wantContract)
		}
		if Digest(contract) != digest {
			t.Errorf("%s: digest %s is not the digest of the contract form", v.Name, digest)
		}
	}
}
