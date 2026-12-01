package main

import (
	"os"

	"nixos-config/tools/prepare"
)

func main() {
	os.Exit(prepare.Run(os.Args[1:], os.Stdout))
}
