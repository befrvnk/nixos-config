package main

import (
	"os"
	"strings"

	"nixos-config/tools/themebridge"
)

func main() {
	environment := map[string]string{}
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		environment[key] = value
	}
	os.Exit(themebridge.Run(os.Args[1:], environment))
}
