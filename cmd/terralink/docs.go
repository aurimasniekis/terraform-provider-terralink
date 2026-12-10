package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/docgen"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/schema"
)

func docs(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("docs", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "directory to write the pages to (required)")
	prefix := fs.String("prefix", docgen.DefaultPrefix, "type prefix to document (terralink.hcl \"prefix\")")
	check := fs.Bool("check", false, "write nothing; exit 1 if the pages in --out are missing or out of date")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: terralink docs --out DIR [--prefix P] [--check] <definition.json>\n\nRenders Markdown reference pages (index.md, resources/*.md, data-sources/*.md) for a Link.")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 || *out == "" {
		fs.Usage()
		return 2
	}
	data, err := os.ReadFile(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	p, err := schema.Parse(data)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", fs.Arg(0), err)
		return 1
	}
	pages, err := docgen.Render(p, docgen.Options{Prefix: *prefix})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	stale := 0
	for _, pg := range pages {
		path := filepath.Join(*out, filepath.FromSlash(pg.Path))
		if *check {
			cur, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(cur, pg.Content) {
				fmt.Fprintf(stderr, "%s is out of date\n", path)
				stale++
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if err := os.WriteFile(path, pg.Content, 0o644); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if *check {
		if stale > 0 {
			fmt.Fprintf(stderr, "%d page(s) out of date; run terralink docs without --check\n", stale)
			return 1
		}
		fmt.Fprintf(stdout, "%d pages up to date in %s\n", len(pages), *out)
		return 0
	}
	fmt.Fprintf(stdout, "wrote %d pages to %s\n", len(pages), *out)
	return 0
}
