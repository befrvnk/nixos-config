package main

import (
	"context"
	"errors"
	"os"

	"nixos-config/tools/safesuspend"
)

func main() {
	if err := safesuspend.Run(context.Background(), os.Args[1:]); err != nil {
		var exitErr *safesuspend.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.Code)
		}
		os.Exit(1)
	}
}
