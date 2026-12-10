package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/docgen"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

// checkExamples parses every example in a definition and checks the
// resource and data blocks of the Link's own types against the schema:
// HCL syntax, unknown arguments, read-only arguments and missing required
// arguments. Examples are written with the default prefix.
func checkExamples(d *schema.Document) []string {
	var problems []string
	check := func(path string, docs schema.Docs) {
		for i, ex := range docs.Examples {
			where := fmt.Sprintf("%s.docs.examples[%d]", path, i)
			problems = append(problems, checkExample(d, where, ex.HCL)...)
		}
	}
	for _, id := range sortedKeys(d.Resources) {
		check("resources."+id, d.Resources[id].Docs)
	}
	for _, id := range sortedKeys(d.DataSources) {
		check("data_sources."+id, d.DataSources[id].Docs)
	}
	return problems
}

func checkExample(d *schema.Document, where, src string) []string {
	file, diags := hclsyntax.ParseConfig([]byte(src), where+".hcl", hcl.InitialPos)
	if diags.HasErrors() {
		return []string{fmt.Sprintf("%s: invalid HCL: %s", where, diags.Error())}
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		return nil
	}
	prefix := docgen.DefaultPrefix + "_" + d.Link.ID + "_"
	var problems []string
	for _, b := range body.Blocks {
		if (b.Type != "resource" && b.Type != "data") || len(b.Labels) == 0 || !strings.HasPrefix(b.Labels[0], prefix) {
			continue
		}
		typ := strings.TrimPrefix(b.Labels[0], prefix)
		var attrs map[string]*schema.Attribute
		if b.Type == "resource" {
			if r := d.Resources[typ]; r != nil && r.Removed == nil {
				attrs = r.Attributes
			}
		} else if ds := d.DataSources[typ]; ds != nil {
			attrs = ds.Attributes
		}
		label := fmt.Sprintf("%s: %s %q", where, b.Type, b.Labels[0])
		if attrs == nil {
			problems = append(problems, label+": the Link defines no such type")
			continue
		}
		set := map[string]bool{}
		for name := range b.Body.Attributes {
			set[name] = true
			if meta[name] {
				continue
			}
			a := attrs[name]
			switch {
			case a == nil:
				problems = append(problems, fmt.Sprintf("%s: unknown argument %q", label, name))
			case !a.Required && !a.Optional:
				problems = append(problems, fmt.Sprintf("%s: %q is read-only and cannot be set", label, name))
			}
		}
		for _, nb := range b.Body.Blocks {
			if !metaBlocks[nb.Type] {
				problems = append(problems, fmt.Sprintf("%s: unexpected block %q (nested attributes use `name = { ... }` syntax)", label, nb.Type))
			}
		}
		for _, name := range sortedKeys(attrs) {
			if attrs[name].Required && !set[name] {
				problems = append(problems, fmt.Sprintf("%s: missing required argument %q", label, name))
			}
		}
	}
	return problems
}

// Terraform meta-arguments and blocks allowed in any resource or data block.
var (
	meta       = map[string]bool{"count": true, "for_each": true, "provider": true, "depends_on": true}
	metaBlocks = map[string]bool{"lifecycle": true, "connection": true, "provisioner": true, "timeouts": true}
)

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
