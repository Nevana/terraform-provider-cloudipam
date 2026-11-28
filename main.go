package main

import (
	"context"
	"log"

	"github.com/Nevana/terraform-provider-cloud-ipam/internal/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
)

//go:generate go tool tfplugindocs generate --provider-name cloudipam

var version = "dev"

func main() {
	err := providerserver.Serve(context.Background(), provider.New(version), providerserver.ServeOpts{
		Address: "registry.terraform.io/nevana/cloudipam",
	})
	if err != nil {
		log.Fatal(err)
	}
}
