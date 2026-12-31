package main

import (
	"flag"
	"log"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6/tf6server"

	"github.com/terraform-routeros/terraform-provider-routeros/routeros"
)

// Generate the Terraform provider documentation using `tfplugindocs`:
// Generate catalog metadata before tfplugindocs compiles the provider schema.
//go:generate go run ./tools/schema_changes/generate_7_25.go -input tools/schema_changes/routeros-7.25-api.json -output routeros/routeros_7_25_catalog.go
//go:generate go run ./tools/schema_changes/generate_7_26.go -input tools/schema_changes/routeros-7.26-api.json -output routeros/routeros_7_26_catalog.go
//go:generate go run github.com/hashicorp/terraform-plugin-docs/cmd/tfplugindocs
//go:generate go run ./tools/nested-docs

func main() {
	var debug bool

	// https://github.com/hashicorp/terraform-docs-common/blob/main/website/docs/plugin/debugging.mdx
	// https://developer.hashicorp.com/terraform/plugin/debugging
	flag.BoolVar(&debug, "debug", false, "set to true to run the provider with support for debuggers like delve")
	flag.Parse()

	// Terraform filters the lines by the level that they begin with, such as [WARN].
	logger := hclog.New(&hclog.LoggerOptions{Level: hclog.Trace, JSONFormat: true})
	log.SetOutput(logger.StandardWriter(&hclog.StandardLoggerOptions{InferLevels: true}))

	var options []tf6server.ServeOpt
	if debug {
		options = append(options, tf6server.WithManagedDebug())
	}
	server := routeros.NewServer(routeros.NewProvider())
	err := tf6server.Serve("registry.terraform.io/TohaUA/routeros", func() tfprotov6.ProviderServer { return server }, options...)
	if err != nil {
		log.Printf("[ERROR] Error starting provider: %s", err)
	}
}
