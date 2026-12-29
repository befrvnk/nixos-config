package main

import (
	"context"
	"fmt"
	"os"

	"nixos-config/tools/ghcommit"
)

func main() {
	if err := ghcommit.Run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
