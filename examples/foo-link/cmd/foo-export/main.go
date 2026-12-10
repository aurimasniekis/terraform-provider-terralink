// Command foo-export writes Foo Link's schema document as a deterministic
// static artifact for independent hosting (CDN, GitHub, object storage).
// The bytes are identical to what foo-gateway serves at
// /terralink/v1/links/foo/schema.
package main

import (
	"flag"
	"fmt"
	"log"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/foo-link/foolink"
)

func main() {
	out := flag.String("out", "schemas/foo.schema.json", "output file")
	flag.Parse()
	frozen, err := foolink.New(foolink.NewStore())
	if err != nil {
		log.Fatal(err)
	}
	if err := frozen.ExportFile(*out); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %s\nversion %s\ndigest  %s\n", *out, frozen.Version(), frozen.Digest())
}
