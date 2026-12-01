// Command statusline prints the Claude Code status line for the JSON payload
// on stdin. Byte-compatible replacement for statusline.py.
package main

import (
	"fmt"
	"io"
	"os"

	"nixos-config/tools/statusline"
)

func main() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	gitPath, ok := os.LookupEnv("GIT_PATH")
	if !ok {
		gitPath = "git"
	}
	fmt.Println(statusline.Render(data, gitPath))
}
