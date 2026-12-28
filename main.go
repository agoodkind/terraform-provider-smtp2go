// Command terraform-provider-smtp2go serves the smtp2go OpenTofu provider
// over the plugin protocol.
package main

import (
	"context"
	"flag"
	"log/slog"
	"os"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"

	"github.com/agoodkind/terraform-provider-smtp2go/internal/provider"
)

const providerAddress = "registry.tf.infra.goodkind.io/goodkind/smtp2go"

// version is set by goreleaser or make install-mirror at link time.
var version = "dev"

func main() {
	var debug bool
	flag.BoolVar(&debug, "debug", false, "run the provider with support for debuggers")
	flag.Parse()

	options := providerserver.ServeOpts{
		Address: providerAddress,
		Debug:   debug,
	}
	slog.Info(
		"provider server starting",
		"address",
		providerAddress,
		"version",
		version,
		"debug",
		debug,
	)

	if err := providerserver.Serve(
		context.Background(),
		provider.New(version),
		options,
	); err != nil {
		slog.Error("provider server stopped", "address", providerAddress, "err", err)
		os.Exit(1)
	}
}
