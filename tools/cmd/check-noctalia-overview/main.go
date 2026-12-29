package main

import (
	"flag"
	"fmt"
	"os"

	"nixos-config/tools/noctaliacheck"
)

func main() {
	only := flag.String("only", "", "run only suites matching name")
	flag.Parse()

	if err := noctaliacheck.RunAll(*only, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "check-noctalia-overview: %v\n", err)
		os.Exit(1)
	}
}
