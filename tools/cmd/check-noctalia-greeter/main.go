package main

import (
	"fmt"
	"os"

	"nixos-config/tools/desktopcheck"
)

func main() {
	policyPath := os.Getenv("GREETER_POLICY")
	keymapProbePath := os.Getenv("GREETER_KEYMAP_PROBE")
	if policyPath == "" || keymapProbePath == "" {
		fmt.Fprintln(os.Stderr, "check-noctalia-greeter: GREETER_POLICY and GREETER_KEYMAP_PROBE must be set")
		os.Exit(2)
	}
	if err := desktopcheck.RunGreeterCheck(policyPath, keymapProbePath); err != nil {
		fmt.Fprintf(os.Stderr, "check-noctalia-greeter: %v\n", err)
		os.Exit(1)
	}
}
