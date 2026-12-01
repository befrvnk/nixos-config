package main

import (
	"fmt"
	"os"

	"nixos-config/tools/overview"
)

func main() {
	if err := overview.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
