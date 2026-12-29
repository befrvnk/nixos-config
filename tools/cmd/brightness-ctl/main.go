package main

import (
	"errors"
	"fmt"
	"os"

	"nixos-config/tools/brightnessctl"
)

func main() {
	if err := brightnessctl.Run(os.Args[1:]); err != nil {
		var exitErr *brightnessctl.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
