package main

import (
	"context"
	"fmt"
	"os"

	"nixos-config/tools/r2cache"
)

func main() {
	if err := r2cache.RunPublish(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
