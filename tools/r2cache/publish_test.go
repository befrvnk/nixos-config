package r2cache

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestResolveTargets(t *testing.T) {
	got, err := ResolveTargets("darwin", nil)
	if err != nil || !slices.Equal(got, DarwinTargets) {
		t.Fatalf("ResolveTargets(darwin) = (%v, %v)", got, err)
	}
	got, err = ResolveTargets("all", nil)
	wantLen := len(LinuxTargets) + len(DarwinTargets) + len(HermiTargets)
	if err != nil || len(got) != wantLen {
		t.Fatalf("ResolveTargets(all) len = %d, err = %v, want %d", len(got), err, wantLen)
	}
	got, err = ResolveTargets("", []string{".#foo"})
	if err != nil || !slices.Equal(got, []string{".#foo"}) {
		t.Fatalf("ResolveTargets(explicit) = (%v, %v)", got, err)
	}
	if _, err := ResolveTargets("", nil); err == nil {
		t.Fatal("expected error with no targets")
	}
	if _, err := ResolveTargets("bogus", nil); err == nil {
		t.Fatal("expected error for unknown target set")
	}
}

func TestStorePathHash(t *testing.T) {
	hash, ok := StorePathHash("/nix/store/abc123def456-hello-1.0")
	if !ok || hash != "abc123def456" {
		t.Fatalf("StorePathHash = (%q, %v)", hash, ok)
	}
	if _, ok := StorePathHash("/not/a/store/path"); ok {
		t.Fatal("expected false for non-store path")
	}
}

func TestParseNarinfo(t *testing.T) {
	narinfo := "StorePath: /nix/store/aaa-app\nURL: nar/xyz.nar.zst\nReferences: bbb-lib ccc-bin\n"
	url, refs := ParseNarinfo(narinfo)
	if url != "nar/xyz.nar.zst" {
		t.Fatalf("url = %q", url)
	}
	if !slices.Equal(refs, []string{"bbb-lib", "ccc-bin"}) {
		t.Fatalf("refs = %v", refs)
	}
}

func newMockCache(t *testing.T, present map[string]bool) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := present[strings.TrimPrefix(r.URL.Path, "/")]
		mu.Unlock()
		if ok {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func overridePublishSeams(t *testing.T, env map[string]string) {
	t.Helper()
	oldEnv := lookupEnv
	oldClient := httpClient
	oldOut := stdout
	oldDelay := httpRetryDelay
	oldEval := nixEvalOutPath
	oldBuild := nixBuild
	oldPathInfo := nixPathInfoR
	oldCopy := nixCopyStage
	oldAWS := runAWS

	lookupEnv = func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	httpClient = &http.Client{}
	stdout = &bytes.Buffer{}
	httpRetryDelay = 1 * time.Millisecond

	t.Cleanup(func() {
		lookupEnv = oldEnv
		httpClient = oldClient
		stdout = oldOut
		httpRetryDelay = oldDelay
		nixEvalOutPath = oldEval
		nixBuild = oldBuild
		nixPathInfoR = oldPathInfo
		nixCopyStage = oldCopy
		runAWS = oldAWS
	})
}

func TestFilterUncachedPaths(t *testing.T) {
	r2 := newMockCache(t, map[string]bool{"aaa.narinfo": true})
	up := newMockCache(t, map[string]bool{"bbb.narinfo": true})
	paths := []string{
		"/nix/store/aaa-in-r2",
		"/nix/store/bbb-in-upstream",
		"/nix/store/ccc-missing",
		"/nix/store/ddd-missing",
	}
	got := FilterUncachedPaths(context.Background(), r2.Client(), r2.URL, []string{up.URL}, paths, 4)
	want := []string{"/nix/store/ccc-missing", "/nix/store/ddd-missing"}
	if !slices.Equal(got, want) {
		t.Fatalf("FilterUncachedPaths = %v, want %v", got, want)
	}
}

func TestPublishCheckOnlySetsGitHubOutputWithoutSecrets(t *testing.T) {
	tmp := t.TempDir()
	ghOut := filepath.Join(tmp, "gh_output")
	ghSummary := filepath.Join(tmp, "gh_summary")

	r2 := newMockCache(t, map[string]bool{"cached.narinfo": true})
	up := newMockCache(t, map[string]bool{})

	overridePublishSeams(t, map[string]string{
		"GITHUB_OUTPUT":       ghOut,
		"GITHUB_STEP_SUMMARY": ghSummary,
	})
	nixEvalOutPath = func(_ context.Context, _ bool, ref string) (string, error) {
		if ref == ".#cached" {
			return "/nix/store/cached-pkg", nil
		}
		return "/nix/store/missing-pkg", nil
	}

	// Case 1: all cached -> needs_publish=false.
	if err := RunPublish(context.Background(), []string{
		"--check-only", "--public-url", r2.URL, "--upstream-caches", up.URL, ".#cached",
	}); err != nil {
		t.Fatalf("RunPublish(cached check-only) error = %v", err)
	}
	gotOut, _ := os.ReadFile(ghOut)
	if !strings.Contains(string(gotOut), "needs_publish=false\n") {
		t.Fatalf("GITHUB_OUTPUT = %q, want needs_publish=false", gotOut)
	}

	// Case 2: missing target -> needs_publish=true (still no secrets required).
	_ = os.Remove(ghOut)
	if err := RunPublish(context.Background(), []string{
		"--check-only", "--public-url", r2.URL, "--upstream-caches", up.URL, ".#missing",
	}); err != nil {
		t.Fatalf("RunPublish(missing check-only) error = %v", err)
	}
	gotOut, _ = os.ReadFile(ghOut)
	if !strings.Contains(string(gotOut), "needs_publish=true\n") {
		t.Fatalf("GITHUB_OUTPUT = %q, want needs_publish=true", gotOut)
	}
}

func TestPublishUploadsNARBeforeNarinfoAndWritesSummary(t *testing.T) {
	tmp := t.TempDir()
	ghSummary := filepath.Join(tmp, "gh_summary")
	var mu sync.Mutex
	r2Present := map[string]bool{}
	r2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ok := r2Present[strings.TrimPrefix(r.URL.Path, "/")]
		mu.Unlock()
		if ok {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(r2.Close)
	up := newMockCache(t, map[string]bool{"dep.narinfo": true})

	overridePublishSeams(t, map[string]string{
		"R2_ACCOUNT_ID":         "acct",
		"R2_ACCESS_KEY_ID":      "key",
		"R2_SECRET_ACCESS_KEY":  "secret",
		"NIX_CACHE_SIGNING_KEY": "nix-cache:deadbeef",
		"GITHUB_STEP_SUMMARY":   ghSummary,
	})
	nixEvalOutPath = func(context.Context, bool, string) (string, error) {
		return "/nix/store/app-1.0", nil
	}
	nixBuild = func(context.Context, bool, []string) error { return nil }
	nixPathInfoR = func(context.Context, []string) ([]string, error) {
		return []string{"/nix/store/dep-1.0", "/nix/store/app-1.0"}, nil
	}
	nixCopyStage = func(_ context.Context, stageDir, keyFile string, _ []string) error {
		if _, err := os.Stat(keyFile); err != nil {
			t.Fatalf("signing key missing during nix copy: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(stageDir, "nar"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(stageDir, "nar/app.nar.zst"), []byte("nar"), 0o644); err != nil {
			return err
		}
		return os.WriteFile(
			filepath.Join(stageDir, "app.narinfo"),
			[]byte("StorePath: /nix/store/app-1.0\nURL: nar/app.nar.zst\nReferences: dep-1.0\n"),
			0o644,
		)
	}
	var uploads []string
	runAWS = func(_ context.Context, _ bool, _ []string, args ...string) ([]byte, error) {
		dest := args[len(args)-1]
		uploads = append(uploads, dest)
		if strings.HasSuffix(dest, "app.narinfo") {
			mu.Lock()
			r2Present["app.narinfo"] = true
			mu.Unlock()
		}
		return nil, nil
	}

	if err := RunPublish(context.Background(), []string{
		"--bucket", "nix-cache", "--public-url", r2.URL, "--upstream-caches", up.URL, ".#app",
	}); err != nil {
		t.Fatalf("RunPublish() error = %v", err)
	}
	want := []string{"s3://nix-cache/nar/app.nar.zst", "s3://nix-cache/app.narinfo"}
	if !slices.Equal(uploads, want) {
		t.Fatalf("uploads = %v, want %v", uploads, want)
	}
	summary, _ := os.ReadFile(ghSummary)
	if !strings.Contains(string(summary), "/nix/store/app-1.0") {
		t.Fatalf("summary = %q, want uploaded path", summary)
	}
}

func TestPublishFailsWhenStagedNARMissing(t *testing.T) {
	r2 := newMockCache(t, map[string]bool{})
	up := newMockCache(t, map[string]bool{})
	overridePublishSeams(t, map[string]string{
		"R2_ACCOUNT_ID":         "acct",
		"R2_ACCESS_KEY_ID":      "key",
		"R2_SECRET_ACCESS_KEY":  "secret",
		"NIX_CACHE_SIGNING_KEY": "nix-cache:deadbeef",
	})
	nixEvalOutPath = func(context.Context, bool, string) (string, error) { return "/nix/store/app-1.0", nil }
	nixBuild = func(context.Context, bool, []string) error { return nil }
	nixPathInfoR = func(context.Context, []string) ([]string, error) { return []string{"/nix/store/app-1.0"}, nil }
	nixCopyStage = func(_ context.Context, stageDir, _ string, _ []string) error {
		if err := os.MkdirAll(stageDir, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(stageDir, "app.narinfo"), []byte("URL: nar/missing.nar.zst\n"), 0o644)
	}
	runAWS = func(context.Context, bool, []string, ...string) ([]byte, error) {
		t.Fatal("runAWS must not be called when staged NAR is missing")
		return nil, nil
	}

	if err := RunPublish(context.Background(), []string{
		"--public-url", r2.URL, "--upstream-caches", up.URL, ".#app",
	}); err == nil || !strings.Contains(err.Error(), "missing staged NAR") {
		t.Fatalf("RunPublish() error = %v, want missing staged NAR", err)
	}
}
