// Package ghcommit commits staged git changes directly to a GitHub branch via
// the GraphQL createCommitOnBranch mutation so GitHub signs the commit
// server-side.
package ghcommit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

const createCommitMutation = "mutation($input: CreateCommitOnBranchInput!) { createCommitOnBranch(input: $input) { commit { oid url } } }"

// DiffEntry describes one staged change parsed from `git diff --raw -z`.
type DiffEntry struct {
	OldMode string
	NewMode string
	Status  string
	Path    string
}

// FileAddition matches GraphQL FileAddition.
type FileAddition struct {
	Path     string `json:"path"`
	Contents string `json:"contents"`
}

// FileDeletion matches GraphQL FileDeletion.
type FileDeletion struct {
	Path string `json:"path"`
}

// Package-level seams overridden in unit tests.
var (
	stdout io.Writer = os.Stdout

	runGHGraphQL = func(ctx context.Context, payload []byte) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "gh", "api", "graphql", "--input", "-")
		cmd.Stdin = bytes.NewReader(payload)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			if stderr.Len() > 0 {
				return nil, fmt.Errorf("gh api graphql: %w: %s", err, strings.TrimSpace(stderr.String()))
			}
			return nil, fmt.Errorf("gh api graphql: %w", err)
		}
		return out, nil
	}
)

// ParseCommitMessage splits a commit message file into headline and trimmed body.
func ParseCommitMessage(content string) (headline, body string, err error) {
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || lines[0] == "" {
		return "", "", errors.New("commit message headline is empty")
	}
	headline = lines[0]
	started := false
	var bodyLines []string
	for _, line := range lines[1:] {
		if !started && strings.TrimSpace(line) == "" {
			continue
		}
		started = true
		bodyLines = append(bodyLines, line)
	}
	body = strings.TrimSuffix(strings.Join(bodyLines, "\n"), "\n")
	return headline, body, nil
}

// ParseDiffRawZ parses NUL-delimited `git diff --cached --raw --no-renames -z HEAD`
// output and rejects entries unsupported by createCommitOnBranch.
func ParseDiffRawZ(raw []byte) ([]DiffEntry, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	tokens := bytes.Split(raw, []byte{0})
	// Trailing NUL produces a final empty token.
	if len(tokens) > 0 && len(tokens[len(tokens)-1]) == 0 {
		tokens = tokens[:len(tokens)-1]
	}
	if len(tokens)%2 != 0 {
		return nil, errors.New("malformed git diff --raw -z output")
	}

	entries := make([]DiffEntry, 0, len(tokens)/2)
	for i := 0; i < len(tokens); i += 2 {
		meta := strings.TrimPrefix(string(tokens[i]), ":")
		path := string(tokens[i+1])
		fields := strings.Fields(meta)
		if len(fields) < 5 {
			return nil, fmt.Errorf("malformed diff metadata for %s: %q", path, meta)
		}
		entry := DiffEntry{
			OldMode: fields[0],
			NewMode: fields[1],
			Status:  fields[4],
			Path:    path,
		}
		if entry.OldMode == "120000" || entry.NewMode == "120000" {
			return nil, fmt.Errorf("symlinks are not supported by createCommitOnBranch: %s", path)
		}
		switch entry.Status {
		case "A":
			if entry.NewMode == "100755" {
				return nil, fmt.Errorf("newly added executable files are not supported by createCommitOnBranch: %s", path)
			}
		case "M":
			if entry.OldMode != entry.NewMode {
				return nil, fmt.Errorf("file mode changes (%s -> %s) are not supported by createCommitOnBranch: %s",
					entry.OldMode, entry.NewMode, path)
			}
		case "D":
		default:
			return nil, fmt.Errorf("unsupported git status %q for %s", entry.Status, path)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// BuildPayload builds the JSON GraphQL request payload for createCommitOnBranch.
func BuildPayload(
	repo, branch, expectedHeadOID, headline, body string,
	additions []FileAddition,
	deletions []FileDeletion,
) ([]byte, error) {
	type commitMessage struct {
		Headline string `json:"headline"`
		Body     string `json:"body,omitempty"`
	}
	type fileChanges struct {
		Additions []FileAddition `json:"additions,omitempty"`
		Deletions []FileDeletion `json:"deletions,omitempty"`
	}
	type branchRef struct {
		RepositoryNameWithOwner string `json:"repositoryNameWithOwner"`
		BranchName              string `json:"branchName"`
	}
	type inputPayload struct {
		Branch          branchRef     `json:"branch"`
		ExpectedHeadOID string        `json:"expectedHeadOid"`
		Message         commitMessage `json:"message"`
		FileChanges     fileChanges   `json:"fileChanges"`
	}
	payload := struct {
		Query     string `json:"query"`
		Variables struct {
			Input inputPayload `json:"input"`
		} `json:"variables"`
	}{
		Query: createCommitMutation,
	}
	payload.Variables.Input = inputPayload{
		Branch: branchRef{
			RepositoryNameWithOwner: repo,
			BranchName:              branch,
		},
		ExpectedHeadOID: expectedHeadOID,
		Message: commitMessage{
			Headline: headline,
			Body:     body,
		},
		FileChanges: fileChanges{
			Additions: additions,
			Deletions: deletions,
		},
	}
	return json.Marshal(payload)
}

func extractCommitOID(response []byte) (string, error) {
	var parsed struct {
		Data struct {
			CreateCommitOnBranch struct {
				Commit struct {
					OID string `json:"oid"`
				} `json:"commit"`
			} `json:"createCommitOnBranch"`
		} `json:"data"`
	}
	if err := json.Unmarshal(response, &parsed); err != nil {
		return "", fmt.Errorf("createCommitOnBranch invalid JSON response:\n%s", string(response))
	}
	oid := parsed.Data.CreateCommitOnBranch.Commit.OID
	if oid == "" {
		return "", fmt.Errorf("createCommitOnBranch did not return a commit OID:\n%s", string(response))
	}
	return oid, nil
}

// Run implements the `gh-commit-branch` CLI.
func Run(ctx context.Context, args []string) error {
	dryRun := false
	if len(args) > 0 && args[0] == "--dry-run" {
		dryRun = true
		args = args[1:]
	}
	if len(args) != 4 {
		return errors.New("Usage: gh-commit-branch [--dry-run] <owner/repo> <branch> <expected-head-oid> <message-file>")
	}
	repo, branch, expectedHeadOID, messageFile := args[0], args[1], args[2], args[3]

	msgBytes, err := os.ReadFile(messageFile)
	if err != nil {
		return fmt.Errorf("message file not found: %s", messageFile)
	}
	headline, body, err := ParseCommitMessage(string(msgBytes))
	if err != nil {
		return err
	}

	if err := exec.CommandContext(ctx, "git", "diff", "--cached", "--quiet").Run(); err == nil {
		return errors.New("no staged changes to commit")
	}

	rawDiff, err := exec.CommandContext(ctx, "git", "diff", "--cached", "--raw", "--no-renames", "-z", "HEAD").Output()
	if err != nil {
		return fmt.Errorf("git diff --cached --raw: %w", err)
	}
	entries, err := ParseDiffRawZ(rawDiff)
	if err != nil {
		return err
	}

	var additions []FileAddition
	var deletions []FileDeletion
	for _, entry := range entries {
		if entry.Status == "D" {
			deletions = append(deletions, FileDeletion{Path: entry.Path})
			continue
		}
		blob, err := exec.CommandContext(ctx, "git", "cat-file", "blob", ":0:"+entry.Path).Output()
		if err != nil {
			return fmt.Errorf("git cat-file blob :0:%s: %w", entry.Path, err)
		}
		additions = append(additions, FileAddition{
			Path:     entry.Path,
			Contents: base64.StdEncoding.EncodeToString(blob),
		})
	}

	payload, err := BuildPayload(repo, branch, expectedHeadOID, headline, body, additions, deletions)
	if err != nil {
		return err
	}

	if dryRun {
		_, err = fmt.Fprintf(stdout, "%s\n", payload)
		return err
	}

	resp, err := runGHGraphQL(ctx, payload)
	if err != nil {
		return err
	}
	oid, err := extractCommitOID(resp)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, oid)
	return err
}
