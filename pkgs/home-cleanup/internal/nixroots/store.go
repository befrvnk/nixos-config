package nixroots

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Store answers read-only reachability questions about the Nix store.
type Store interface {
	// Closure returns paths and everything they reference, transitively.
	Closure(paths []string) ([]string, error)
	// Sizes returns the NAR size in bytes of each path.
	Sizes(paths []string) (map[string]int64, error)
}

// InvalidPathError reports a path that is not a valid store path, for example
// because a root still points at a path that was already garbage collected.
type InvalidPathError struct{ Path string }

func (err *InvalidPathError) Error() string {
	return fmt.Sprintf("path %s is not valid", err.Path)
}

// Runner executes a command and returns its standard output. Failures must
// include the command's standard error in the returned error.
type Runner func(name string, args ...string) ([]byte, error)

// NixStore implements Store with `nix-store --query`, which never modifies
// the store. Only --requisites and --size queries are issued.
type NixStore struct {
	Command string
	Run     Runner
}

const (
	closureChunk = 200
	sizeChunk    = 500
)

var invalidPathMessage = regexp.MustCompile(`path '([^']+)' is not valid`)

func ExecRunner(name string, args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	command := exec.Command(name, args...)
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return output, nil
}

// FindNixStore locates the nix-store binary on PATH or in the default
// multi-user profile.
func FindNixStore() (string, error) {
	if path, err := exec.LookPath("nix-store"); err == nil {
		return path, nil
	}
	const fallback = "/nix/var/nix/profiles/default/bin/nix-store"
	if _, err := os.Stat(fallback); err == nil {
		return fallback, nil
	}
	return "", fmt.Errorf("nix-store not found on PATH or at %s", fallback)
}

func (store NixStore) query(arguments []string) ([]byte, error) {
	output, err := store.Run(store.Command, arguments...)
	if err != nil {
		if match := invalidPathMessage.FindStringSubmatch(err.Error()); match != nil {
			return nil, &InvalidPathError{Path: match[1]}
		}
		return nil, err
	}
	return output, nil
}

func (store NixStore) Closure(paths []string) ([]string, error) {
	seen := make(map[string]struct{})
	for start := 0; start < len(paths); start += closureChunk {
		end := min(start+closureChunk, len(paths))
		output, err := store.query(append([]string{"--query", "--requisites"}, paths[start:end]...))
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(output), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				seen[line] = struct{}{}
			}
		}
	}
	result := make([]string, 0, len(seen))
	for path := range seen {
		result = append(result, path)
	}
	sort.Strings(result)
	return result, nil
}

func (store NixStore) Sizes(paths []string) (map[string]int64, error) {
	sizes := make(map[string]int64, len(paths))
	for start := 0; start < len(paths); start += sizeChunk {
		chunk := paths[start:min(start+sizeChunk, len(paths))]
		output, err := store.query(append([]string{"--query", "--size"}, chunk...))
		if err != nil {
			return nil, err
		}
		fields := strings.Fields(string(output))
		if len(fields) != len(chunk) {
			return nil, fmt.Errorf("nix-store returned %d sizes for %d paths", len(fields), len(chunk))
		}
		for index, field := range fields {
			size, err := strconv.ParseInt(field, 10, 64)
			if err != nil {
				return nil, fmt.Errorf("parse size of %s: %w", chunk[index], err)
			}
			sizes[chunk[index]] = size
		}
	}
	return sizes, nil
}
