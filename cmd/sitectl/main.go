// sitectl manages the sites of one server: Docker containers behind Traefik, MySQL, SFTP, git deploys.
// See docs/spec.md.
package main

import (
	"os"

	"github.com/shestakov2103/sitectl/internal/cli"
)

// version is set at build time: -ldflags "-X main.version=v1.0.0".
var version = "dev"

func main() {
	os.Exit(cli.Execute(version))
}
