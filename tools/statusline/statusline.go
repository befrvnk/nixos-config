// Package statusline renders the Claude Code status line from a JSON payload.
// It is a byte-compatible port of the former Python implementation
// (home-manager/shared/claude-code/statusline.py). The golden files under
// testdata/golden were captured from that script and pin this behavior.
package statusline

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	blue    = "\x1b[34m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	red     = "\x1b[31m"
	magenta = "\x1b[35m"
	reset   = "\x1b[0m"
	boldRed = "\x1b[1;31m"
)

const defaultContextSize = 200000

// gitCommand is a variable so tests can fake git responses.
var gitCommand = func(gitPath string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return exec.CommandContext(ctx, gitPath, args...).Output()
}

type modelInfo struct {
	DisplayName *string `json:"display_name"`
}

type rateWindow struct {
	UsedPercentage *float64 `json:"used_percentage"`
}

type contextWindow struct {
	ContextWindowSize *int            `json:"context_window_size"`
	UsedPercentage    *float64        `json:"used_percentage"`
	CurrentUsage      *map[string]any `json:"current_usage"`
	TotalInputTokens  *int            `json:"total_input_tokens"`
}

type payload struct {
	Model         *modelInfo            `json:"model"`
	ContextWindow contextWindow         `json:"context_window"`
	RateLimits    map[string]rateWindow `json:"rate_limits"`
}

// Render produces the status line for a Claude Code JSON payload. Malformed
// input renders the same "[error]" line the Python script printed.
func Render(data []byte, gitPath string) string {
	var input payload
	if err := json.Unmarshal(data, &input); err != nil {
		return red + "[error]" + reset
	}

	model := "unknown"
	if input.Model != nil && input.Model.DisplayName != nil {
		model = *input.Model.DisplayName
	}

	currentTokens, contextSize, used := contextNumbers(&input.ContextWindow)
	percent := 0
	switch {
	case used != nil:
		percent = int(*used)
	case contextSize > 0:
		percent = int((float64(currentTokens) / float64(contextSize)) * 100)
	}

	folder := ""
	if wd, err := os.Getwd(); err == nil {
		folder = filepath.Base(wd)
	}

	tokens := formatTokens(currentTokens) + "/" + formatTokens(contextSize)
	return blue + folder + reset + gitInfo(gitPath) + " " + magenta + model + reset + " " +
		colorForPercent(percent) + tokens + " (" + strconv.Itoa(percent) + "%)" + reset +
		rateLine(input.RateLimits)
}

func contextNumbers(cw *contextWindow) (tokens int, size int, used *float64) {
	size = defaultContextSize
	if cw.ContextWindowSize != nil {
		size = *cw.ContextWindowSize
	}
	if cw.UsedPercentage != nil {
		u := *cw.UsedPercentage
		return int((u / 100) * float64(size)), size, &u
	}
	if cw.CurrentUsage != nil && len(*cw.CurrentUsage) > 0 {
		cu := *cw.CurrentUsage
		tokens = number(cu, "input_tokens") +
			number(cu, "cache_creation_input_tokens") +
			number(cu, "cache_read_input_tokens") +
			number(cu, "output_tokens")
		return tokens, size, nil
	}
	if cw.TotalInputTokens != nil {
		return *cw.TotalInputTokens, size, nil
	}
	return 0, size, nil
}

func number(m map[string]any, key string) int {
	f, ok := m[key].(float64)
	if !ok {
		return 0
	}
	return int(f)
}

func formatTokens(tokens int) string {
	if tokens >= 1000 {
		return strconv.Itoa(tokens/1000) + "k"
	}
	return strconv.Itoa(tokens)
}

func colorForPercent(percent int) string {
	switch {
	case percent < 50:
		return green
	case percent < 75:
		return yellow
	case percent < 90:
		return red
	default:
		return boldRed
	}
}

func rateLine(limits map[string]rateWindow) string {
	if len(limits) == 0 {
		return ""
	}
	var parts []string
	for _, entry := range [2]struct{ key, label string }{
		{"five_hour", "5h"},
		{"seven_day", "7d"},
	} {
		window, ok := limits[entry.key]
		if !ok || window.UsedPercentage == nil {
			continue
		}
		pct := int(*window.UsedPercentage)
		parts = append(parts, colorForPercent(pct)+entry.label+":"+strconv.Itoa(pct)+"%"+reset)
	}
	if len(parts) == 0 {
		return ""
	}
	return " " + strings.Join(parts, " ")
}

func gitInfo(gitPath string) string {
	out, err := gitCommand(gitPath, "branch", "--show-current")
	if err != nil {
		return ""
	}
	branch := strings.TrimSpace(string(out))
	if branch == "" {
		return ""
	}
	status, err := gitCommand(gitPath, "status", "--porcelain")
	if err != nil {
		return ""
	}
	if strings.TrimSpace(string(status)) != "" {
		return " " + yellow + branch + "*" + reset
	}
	return " " + green + branch + reset
}
