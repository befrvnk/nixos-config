package ghcommit

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseCommitMessage(t *testing.T) {
	headline, body, err := ParseCommitMessage("chore: flake-update\n\n\nline one\nline two\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if headline != "chore: flake-update" {
		t.Fatalf("headline = %q", headline)
	}
	if body != "line one\nline two" {
		t.Fatalf("body = %q, want %q", body, "line one\nline two")
	}

	headline, body, err = ParseCommitMessage("single line\n\n")
	if err != nil || headline != "single line" || body != "" {
		t.Fatalf("single line = (%q, %q, %v)", headline, body, err)
	}

	if _, _, err := ParseCommitMessage("\nbody only\n"); err == nil {
		t.Fatal("expected error for empty headline")
	}
}

func TestParseDiffRawZ(t *testing.T) {
	raw := []byte(strings.Join([]string{
		":000000 100644 0000000 aaa A", "new file.txt",
		":100644 100644 aaa bbb M", "mod.txt",
		":100644 000000 bbb 0000000 D", "gone.txt",
		"",
	}, "\x00"))
	entries, err := ParseDiffRawZ(raw)
	if err != nil {
		t.Fatalf("ParseDiffRawZ error = %v", err)
	}
	if len(entries) != 3 || entries[0].Path != "new file.txt" || entries[2].Status != "D" {
		t.Fatalf("entries = %+v", entries)
	}

	rejectCases := []struct {
		name string
		raw  string
	}{
		{"symlink", ":000000 120000 0000000 aaa A\x00link\x00"},
		{"exec-add", ":000000 100755 0000000 aaa A\x00run.sh\x00"},
		{"mode-change", ":100644 100755 aaa bbb M\x00run.sh\x00"},
		{"unsupported-status", ":100644 100644 aaa bbb T\x00weird\x00"},
	}
	for _, tc := range rejectCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseDiffRawZ([]byte(tc.raw)); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func initTestRepo(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "modify.txt"), []byte("before\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "delete.txt"), []byte("bye\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "modify.txt", "delete.txt")
	run("commit", "-m", "init")
	head := run("rev-parse", "HEAD")

	// Stage add, modify, and delete.
	if err := os.WriteFile(filepath.Join(dir, "add.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "modify.txt"), []byte("after\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "delete.txt")); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")

	msgFile := filepath.Join(dir, "msg.txt")
	if err := os.WriteFile(msgFile, []byte("Update files\n\nBody text.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })
	return head, msgFile
}

func TestDryRunOnRealGitRepo(t *testing.T) {
	head, msgFile := initTestRepo(t)
	var outBuf bytes.Buffer
	oldOut := stdout
	stdout = &outBuf
	t.Cleanup(func() { stdout = oldOut })

	if err := Run(context.Background(), []string{"--dry-run", "owner/repo", "main", head, msgFile}); err != nil {
		t.Fatalf("Run(--dry-run) error = %v", err)
	}

	var decoded struct {
		Variables struct {
			Input struct {
				ExpectedHeadOID string `json:"expectedHeadOid"`
				Message         struct {
					Headline string `json:"headline"`
					Body     string `json:"body"`
				} `json:"message"`
				FileChanges struct {
					Additions []FileAddition `json:"additions"`
					Deletions []FileDeletion `json:"deletions"`
				} `json:"fileChanges"`
			} `json:"input"`
		} `json:"variables"`
	}
	if err := json.Unmarshal(outBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("invalid JSON payload: %v", err)
	}
	in := decoded.Variables.Input
	if in.ExpectedHeadOID != head || in.Message.Headline != "Update files" || in.Message.Body != "Body text." {
		t.Fatalf("unexpected header/message: %+v", in)
	}
	if len(in.FileChanges.Additions) != 2 || len(in.FileChanges.Deletions) != 1 {
		t.Fatalf("unexpected changes: %+v", in.FileChanges)
	}
	if in.FileChanges.Additions[0].Path != "add.txt" ||
		in.FileChanges.Additions[0].Contents != base64.StdEncoding.EncodeToString([]byte("hello")) {
		t.Fatalf("unexpected add entry: %+v", in.FileChanges.Additions[0])
	}
	if in.FileChanges.Deletions[0].Path != "delete.txt" {
		t.Fatalf("unexpected delete entry: %+v", in.FileChanges.Deletions[0])
	}
}

func TestSubmitGraphQLReturnsOIDAndHandlesErrors(t *testing.T) {
	head, msgFile := initTestRepo(t)
	var outBuf bytes.Buffer
	oldOut := stdout
	oldGH := runGHGraphQL
	stdout = &outBuf
	t.Cleanup(func() {
		stdout = oldOut
		runGHGraphQL = oldGH
	})

	runGHGraphQL = func(context.Context, []byte) ([]byte, error) {
		return []byte(`{"data":{"createCommitOnBranch":{"commit":{"oid":"deadbeef"}}}}`), nil
	}
	if err := Run(context.Background(), []string{"owner/repo", "main", head, msgFile}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if strings.TrimSpace(outBuf.String()) != "deadbeef" {
		t.Fatalf("stdout = %q, want deadbeef", outBuf.String())
	}

	runGHGraphQL = func(context.Context, []byte) ([]byte, error) {
		return []byte(`{"errors":[{"message":"denied"}]}`), nil
	}
	if err := Run(context.Background(), []string{"owner/repo", "main", head, msgFile}); err == nil {
		t.Fatal("expected error when response omits commit OID")
	}
}
