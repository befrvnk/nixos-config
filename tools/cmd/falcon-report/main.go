package main

import (
	"fmt"
	"os"

	"nixos-config/tools/falconreport"
)

func main() {
	if err := falconreport.Run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
