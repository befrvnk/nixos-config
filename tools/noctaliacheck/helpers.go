package noctaliacheck

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

func cloneEnv(dropExact []string, dropPrefixes []string, set map[string]string) []string {
	dropMap := make(map[string]bool, len(dropExact))
	for _, k := range dropExact {
		dropMap[k] = true
	}
	envMap := make(map[string]string)
	for _, entry := range os.Environ() {
		eq := strings.IndexByte(entry, '=')
		if eq < 0 {
			continue
		}
		k, v := entry[:eq], entry[eq+1:]
		if dropMap[k] {
			continue
		}
		skip := false
		for _, p := range dropPrefixes {
			if strings.HasPrefix(k, p) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		envMap[k] = v
	}
	for k, v := range set {
		envMap[k] = v
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}

func runCmd(timeout time.Duration, name string, args []string, env []string, dir string, stdin string) (stdout, stderr string, exitCode int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	if env != nil {
		cmd.Env = env
	}
	if dir != "" {
		cmd.Dir = dir
	}
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return outBuf.String(), errBuf.String(), -1, fmt.Errorf("%s timed out after %s", name, timeout)
	}
	if runErr != nil {
		if ee, ok := runErr.(*exec.ExitError); ok {
			return outBuf.String(), errBuf.String(), ee.ExitCode(), nil
		}
		return outBuf.String(), errBuf.String(), -1, runErr
	}
	return outBuf.String(), errBuf.String(), 0, nil
}

func renderNoctaliaTheme(noctaliaBin, templatePath, outputPath, mode string, palette map[string]string, tokenRe *regexp.Regexp, env []string, tmpDir string) (string, error) {
	tplBytes, err := os.ReadFile(templatePath)
	if err != nil {
		return "", fmt.Errorf("read template %s: %w", templatePath, err)
	}
	tokens := make(map[string]bool)
	for _, m := range tokenRe.FindAllStringSubmatch(string(tplBytes), -1) {
		tokens[m[1]] = true
	}
	fixture := make(map[string]map[string]string, len(palette))
	for pMode, color := range palette {
		colors := make(map[string]string, len(tokens))
		for tok := range tokens {
			colors[tok] = color
		}
		fixture[pMode] = colors
	}
	data, err := json.Marshal(fixture)
	if err != nil {
		return "", err
	}
	fixturePath := filepath.Join(tmpDir, "colors.json")
	if err := os.WriteFile(fixturePath, data, 0o644); err != nil {
		return "", err
	}
	_, stderr, code, err := runCmd(30*time.Second, noctaliaBin, []string{
		"theme", "--theme-json", fixturePath, "--both",
		"--default-mode", mode, "--render", templatePath + ":" + outputPath,
	}, env, "", "")
	if err != nil {
		return "", err
	}
	if code != 0 {
		return "", fmt.Errorf("noctalia theme render failed (exit %d): %s", code, stderr)
	}
	outBytes, err := os.ReadFile(outputPath)
	if err != nil {
		return "", err
	}
	rendered := string(outBytes)
	if strings.Contains(rendered, "{{") {
		return "", fmt.Errorf("unrendered placeholder left in %s", outputPath)
	}
	return rendered, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

func fileInode(path string) (uint64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, fmt.Errorf("cannot get Stat_t for %s", path)
	}
	return st.Ino, nil
}

func fileModePerm(path string) (os.FileMode, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func isSymlink(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

func isRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
