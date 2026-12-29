package r2cache

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	defaultBucket    = "nix-cache"
	defaultPublicURL = "https://nix-cache.befrvnk.dev"
	defaultUpstream  = "https://cache.nixos.org"
)

// Package-level seams overridden in unit tests.
var (
	lookupEnv            = os.LookupEnv
	httpClient           = &http.Client{}
	stdout     io.Writer = os.Stdout

	nixEvalOutPath = func(ctx context.Context, acceptFlakeConfig bool, ref string) (string, error) {
		args := []string{"eval", "--raw"}
		if acceptFlakeConfig {
			args = append(args, "--accept-flake-config")
		}
		args = append(args, ref+".outPath")
		out, err := exec.CommandContext(ctx, "nix", args...).Output()
		if err != nil {
			return "", fmt.Errorf("nix eval %s: %w", ref, err)
		}
		return strings.TrimSpace(string(out)), nil
	}

	nixBuild = func(ctx context.Context, acceptFlakeConfig bool, refs []string) error {
		args := []string{"build", "--no-link"}
		if acceptFlakeConfig {
			args = append(args, "--accept-flake-config")
		}
		args = append(args, refs...)
		cmd := exec.CommandContext(ctx, "nix", args...)
		cmd.Stdout = stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	nixPathInfoR = func(ctx context.Context, paths []string) ([]string, error) {
		args := append([]string{"path-info", "-r"}, paths...)
		out, err := exec.CommandContext(ctx, "nix", args...).Output()
		if err != nil {
			return nil, fmt.Errorf("nix path-info -r: %w", err)
		}
		var result []string
		for _, line := range strings.Split(string(out), "\n") {
			if p := strings.TrimSpace(line); p != "" {
				result = append(result, p)
			}
		}
		return result, nil
	}

	nixCopyStage = func(ctx context.Context, stageDir, keyFile string, paths []string) error {
		dest := fmt.Sprintf("file://%s?compression=zstd&parallel-compression=true&secret-key=%s", stageDir, keyFile)
		args := append([]string{"copy", "--to", dest}, paths...)
		cmd := exec.CommandContext(ctx, "nix", args...)
		cmd.Stdout = stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	runAWS = func(ctx context.Context, acceptFlakeConfig bool, extraEnv []string, args ...string) ([]byte, error) {
		var cmd *exec.Cmd
		if _, err := exec.LookPath("aws"); err == nil {
			cmd = exec.CommandContext(ctx, "aws", args...)
		} else {
			nixArgs := []string{"shell"}
			if acceptFlakeConfig {
				nixArgs = append(nixArgs, "--accept-flake-config")
			}
			nixArgs = append(nixArgs, "--inputs-from", ".", "nixpkgs#awscli2", "--command", "aws")
			nixArgs = append(nixArgs, args...)
			cmd = exec.CommandContext(ctx, "nix", nixArgs...)
		}
		cmd.Env = append(os.Environ(), extraEnv...)
		cmd.Stderr = os.Stderr
		return cmd.Output()
	}
)

func envOrDefault(key, fallback string) string {
	if v, ok := lookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func appendFile(path, text string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.WriteString(f, text)
	return err
}

func writeGitHubOutput(key, value string) {
	if path, ok := lookupEnv("GITHUB_OUTPUT"); ok && path != "" {
		_ = appendFile(path, fmt.Sprintf("%s=%s\n", key, value))
	}
}

func writeStepSummary(text string) {
	if path, ok := lookupEnv("GITHUB_STEP_SUMMARY"); ok && path != "" {
		_ = appendFile(path, text)
	}
}

func awsEnv(accountID, accessKey, secretKey string) (endpointURL string, env []string) {
	endpointURL = fmt.Sprintf("https://%s.r2.cloudflarestorage.com", accountID)
	env = []string{
		"AWS_ACCESS_KEY_ID=" + accessKey,
		"AWS_SECRET_ACCESS_KEY=" + secretKey,
		// Cloudflare R2 rejects AWS SDK v2 default flexible checksum trailers on PUT.
		"AWS_REQUEST_CHECKSUM_CALCULATION=when_required",
		"AWS_RESPONSE_CHECKSUM_VALIDATION=when_required",
	}
	return endpointURL, env
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

// RunPublish implements the `r2-cache-publish` CLI.
func RunPublish(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("r2-cache-publish", flag.ContinueOnError)
	targetSet := fs.String("target-set", "", "Target set: linux, darwin, hermi, or all")
	checkOnly := fs.Bool("check-only", false, "Only check whether any targets are uncached; sets needs_publish in GITHUB_OUTPUT")
	bucket := fs.String("bucket", envOrDefault("R2_BUCKET", defaultBucket), "R2 bucket name")
	publicURL := fs.String("public-url", envOrDefault("R2_PUBLIC_URL", defaultPublicURL), "Public cache URL")
	upstreamRaw := fs.String("upstream-caches", envOrDefault("R2_UPSTREAM_CACHES", defaultUpstream), "Space-separated upstream cache URLs")
	acceptDefault := envOrDefault("NIX_ACCEPT_FLAKE_CONFIG", "true") == "true"
	acceptFlakeConfig := fs.Bool("accept-flake-config", acceptDefault, "Pass --accept-flake-config to nix commands")
	if err := fs.Parse(args); err != nil {
		return err
	}

	targets, err := ResolveTargets(*targetSet, fs.Args())
	if err != nil {
		return err
	}
	upstreams := strings.Fields(*upstreamRaw)

	var missingRefs []string
	var missingPaths []string
	var cachedPaths []string
	for _, ref := range targets {
		outPath, err := nixEvalOutPath(ctx, *acceptFlakeConfig, ref)
		if err != nil {
			return err
		}
		if NarinfoExists(ctx, httpClient, *publicURL, outPath) {
			fmt.Fprintf(stdout, "Already cached in R2: %s\n", outPath)
			cachedPaths = append(cachedPaths, outPath)
			continue
		}
		inUpstream := false
		for _, upstream := range upstreams {
			if NarinfoExists(ctx, httpClient, upstream, outPath) {
				inUpstream = true
				break
			}
		}
		if inUpstream {
			fmt.Fprintf(stdout, "Already cached upstream: %s\n", outPath)
			cachedPaths = append(cachedPaths, outPath)
			continue
		}
		fmt.Fprintf(stdout, "Missing from R2: %s (%s)\n", outPath, ref)
		missingRefs = append(missingRefs, ref)
		missingPaths = append(missingPaths, outPath)
	}

	if *checkOnly {
		if len(missingRefs) > 0 {
			writeGitHubOutput("needs_publish", "true")
			fmt.Fprintf(stdout, "%d target(s) need publishing.\n", len(missingRefs))
		} else {
			writeGitHubOutput("needs_publish", "false")
			fmt.Fprintf(stdout, "All %d target(s) are already cached.\n", len(cachedPaths))
			writeStepSummary(fmt.Sprintf("### R2 binary cache (%s)\n- All %d target(s) already cached; nothing uploaded.\n", *publicURL, len(cachedPaths)))
		}
		return nil
	}

	if len(missingRefs) == 0 {
		fmt.Fprintf(stdout, "All %d target(s) are already cached.\n", len(cachedPaths))
		writeStepSummary(fmt.Sprintf("### R2 binary cache (%s)\n- All %d target(s) already cached; nothing uploaded.\n", *publicURL, len(cachedPaths)))
		return nil
	}

	accountID, _ := lookupEnv("R2_ACCOUNT_ID")
	accessKey, _ := lookupEnv("R2_ACCESS_KEY_ID")
	secretKey, _ := lookupEnv("R2_SECRET_ACCESS_KEY")
	signingKey, _ := lookupEnv("NIX_CACHE_SIGNING_KEY")
	if accountID == "" || accessKey == "" || secretKey == "" || signingKey == "" {
		return errors.New("R2_ACCOUNT_ID, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY, and NIX_CACHE_SIGNING_KEY must be set")
	}

	fmt.Fprintf(stdout, "Building %d uncached target(s)...\n", len(missingRefs))
	if err := nixBuild(ctx, *acceptFlakeConfig, missingRefs); err != nil {
		return err
	}

	closurePaths, err := nixPathInfoR(ctx, missingPaths)
	if err != nil {
		return err
	}
	closurePaths = dedupeStrings(closurePaths)
	fmt.Fprintf(stdout, "Checking %d runtime closure path(s) against upstream and R2 caches...\n", len(closurePaths))
	toUpload := FilterUncachedPaths(ctx, httpClient, *publicURL, upstreams, closurePaths, 16)
	if len(toUpload) == 0 {
		fmt.Fprintf(stdout, "All runtime closure paths are already available upstream or at %s.\n", *publicURL)
		return nil
	}

	workDir, err := os.MkdirTemp("", "r2-cache-publish-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workDir)
	if err := os.Chmod(workDir, 0o700); err != nil {
		return err
	}
	keyFile := filepath.Join(workDir, "signing.key")
	stageDir := filepath.Join(workDir, "cache")
	if err := os.WriteFile(keyFile, []byte(signingKey+"\n"), 0o600); err != nil {
		return err
	}

	fmt.Fprintf(stdout, "Staging signed binary cache artifacts for %d target(s)...\n", len(missingPaths))
	if err := nixCopyStage(ctx, stageDir, keyFile, missingPaths); err != nil {
		return err
	}
	_ = os.Remove(keyFile)

	endpointURL, env := awsEnv(accountID, accessKey, secretKey)
	fmt.Fprintf(stdout, "Uploading %d non-upstream store path(s) to s3://%s...\n", len(toUpload), *bucket)
	for _, path := range toUpload {
		hash, ok := StorePathHash(path)
		if !ok {
			return fmt.Errorf("invalid store path: %s", path)
		}
		narinfoPath := filepath.Join(stageDir, hash+".narinfo")
		narinfoBytes, err := os.ReadFile(narinfoPath)
		if err != nil {
			return fmt.Errorf("missing staged narinfo for %s: %w", path, err)
		}
		narURL, _ := ParseNarinfo(string(narinfoBytes))
		if narURL == "" {
			return fmt.Errorf("missing URL in staged narinfo for %s", path)
		}
		narPath := filepath.Join(stageDir, narURL)
		if _, err := os.Stat(narPath); err != nil {
			return fmt.Errorf("missing staged NAR for %s", path)
		}

		// Upload NAR before .narinfo so clients never observe a dangling .narinfo.
		if _, err := runAWS(ctx, *acceptFlakeConfig, env,
			"s3", "cp",
			"--endpoint-url", endpointURL,
			"--region", "auto",
			"--content-type", "application/x-nix-nar",
			"--only-show-errors",
			narPath,
			fmt.Sprintf("s3://%s/%s", *bucket, narURL),
		); err != nil {
			return fmt.Errorf("upload NAR for %s: %w", path, err)
		}
		if _, err := runAWS(ctx, *acceptFlakeConfig, env,
			"s3", "cp",
			"--endpoint-url", endpointURL,
			"--region", "auto",
			"--content-type", "text/x-nix-narinfo",
			"--only-show-errors",
			narinfoPath,
			fmt.Sprintf("s3://%s/%s.narinfo", *bucket, hash),
		); err != nil {
			return fmt.Errorf("upload narinfo for %s: %w", path, err)
		}
	}

	fmt.Fprintf(stdout, "Verifying public availability at %s...\n", *publicURL)
	for _, path := range toUpload {
		if !NarinfoExists(ctx, httpClient, *publicURL, path) {
			return fmt.Errorf("uploaded path is not readable at %s: %s", *publicURL, path)
		}
	}

	fmt.Fprintf(stdout, "Published %d path(s) to %s.\n", len(toUpload), *publicURL)
	var b strings.Builder
	fmt.Fprintf(&b, "### Published to R2 binary cache\n- Cache: `%s`\n- Uploaded paths (%d):\n", *publicURL, len(toUpload))
	for _, path := range toUpload {
		fmt.Fprintf(&b, "  - `%s`\n", path)
	}
	writeStepSummary(b.String())
	return nil
}
