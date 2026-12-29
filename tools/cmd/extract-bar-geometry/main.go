package main

import (
	"fmt"
	"os"

	"nixos-config/tools/noctaliaextract"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <original-dir> <patched-dir>\n", os.Args[0])
		os.Exit(2)
	}
	out, err := noctaliaextract.ExtractBarGeometry(os.Args[1], os.Args[2])
	if err != nil {
		fmt.Fprintf(os.Stderr, "extract-bar-geometry: %v\n", err)
		os.Exit(1)
	}
	fmt.Print(out)
}
