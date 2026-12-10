// Command terraform-provider-terralink is the TerraLink Terraform provider.
//
// Before serving Terraform it loads terralink.hcl (from TERRALINK_CONFIG or
// the working directory Terraform starts it in), resolves every Link
// definition through .terralink.cache or its source, and freezes the result.
// The frozen snapshot is the only schema this process ever advertises.
package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/buildinfo"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/plog"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/provider"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/snapshot"
	"github.com/aurimasniekis/terraform-provider-terralink/internal/source"
)

// Set at build time with -ldflags "-X main.version=... -X main.address=...".
var (
	version = "dev"
	address = provider.DefaultAddress
)

func main() {
	version = buildinfo.Current(version)
	var debug bool
	flag.BoolVar(&debug, "debug", false, "start the provider in debug mode for use with delve")
	flag.Parse()

	ctx := context.Background()
	// Terraform captures provider stderr into its own log (TF_LOG).
	logger := slog.New(plog.New(os.Stderr, slog.LevelInfo))
	snap, err := snapshot.Load(ctx, snapshot.Options{
		Fetcher: source.Default{UserAgent: "terraform-provider-terralink/" + version},
		Logger:  logger,
	})
	if err != nil {
		logger.Error("terralink initialization failed", "error", err.Error())
	}
	p := provider.New(version, address, snap, err)
	if err := providerserver.Serve(ctx, p.Factory(), providerserver.ServeOpts{Address: address, Debug: debug}); err != nil {
		log.Fatal(err)
	}
}
