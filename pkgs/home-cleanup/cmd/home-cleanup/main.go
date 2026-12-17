package main

import (
	"os"
	"time"

	"github.com/befrvnk/nixos-config/pkgs/home-cleanup/internal/app"
	"github.com/befrvnk/nixos-config/pkgs/home-cleanup/internal/cleanup"
	"github.com/befrvnk/nixos-config/pkgs/home-cleanup/internal/nixroots"
)

func analyzeNixRoots(home string, staleAfter time.Duration) (nixroots.Report, error) {
	config, err := nixroots.DefaultConfig(home, staleAfter)
	if err != nil {
		return nixroots.Report{}, err
	}
	return nixroots.Analyze(config)
}

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		os.Stderr.WriteString("error: determine home directory: " + err.Error() + "\n")
		os.Exit(1)
	}

	os.Exit(app.Run(
		os.Args[1:],
		os.Stdin,
		os.Stdout,
		os.Stderr,
		app.Dependencies{
			Home:          home,
			Ignores:       cleanup.GitIgnoreChecker{},
			CurrentStatus: cleanup.DetectStatus,
			NixRoots:      analyzeNixRoots,
		},
	))
}
