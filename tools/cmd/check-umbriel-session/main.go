package main

import (
	"fmt"
	"os"

	"nixos-config/tools/desktopcheck"
)

func main() {
	policyPath := os.Getenv("UMBRIEL_POLICY")
	if policyPath == "" {
		fmt.Fprintln(os.Stderr, "check-umbriel-session: UMBRIEL_POLICY must be set")
		os.Exit(2)
	}
	if err := desktopcheck.RunUmbrielCheck(policyPath); err != nil {
		fmt.Fprintf(os.Stderr, "check-umbriel-session: %v\n", err)
		os.Exit(1)
	}
}
