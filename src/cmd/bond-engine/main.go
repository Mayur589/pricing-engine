package main

import (
	"os"

	"github.com/Mayur589/pricing-engine/src/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdout, os.Stderr))
}
