// Command platform-export writes Platform Link's schema document.
package main

import (
	"flag"
	"fmt"
	"log"

	"github.com/aurimasniekis/terraform-provider-terralink/examples/platform-link/platformlink"
)

func main() {
	out := flag.String("out", "schemas/platform.schema.json", "output file")
	flag.Parse()
	frozen, err := platformlink.New(platformlink.NewStore())
	if err != nil {
		log.Fatal(err)
	}
	if err := frozen.ExportFile(*out); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %s\nversion %s\ndigest  %s\n", *out, frozen.Version(), frozen.Digest())
}
