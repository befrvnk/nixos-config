package noctaliaextract

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

var (
	autoHideSlideExtraRe = regexp.MustCompile(`constexpr float kAutoHideSlideExtraPx = [^;]+;`)
	slidePredicateRe     = regexp.MustCompile(`  bool (\w+)\(const BarConfig& cfg\) noexcept \{ return cfg\.isAutoHideEnabled\(\); \}`)
	ipcAnimateRe         = regexp.MustCompile(`instance\.animations\.animate\(\s*current,\s*target,\s*([^,\n]+),\s*([^,\n]+),`)

	barGeometryPatterns = []string{
		`\n  (?:\[\[nodiscard\]\] )?int (barAutoHideEdgeGutter|barSurfaceEdgeGutter)\(const BarConfig& cfg\)`,
		`\n  struct BarVisualGeometry \{`,
		`\n  struct BarSurfaceSpec \{`,
		`\n  BarSurfaceSpec computeBarSurfaceSpec\(`,
		`\n  barInnerSurfaceExtension\(const BarConfig& cfg`,
		`\n  BarVisualGeometry computeBarVisualGeometry\(`,
		`\n  InputRect barContentInputRegion\(`,
		`\n  std::pair<float, float> computeAutoHideHiddenDelta\(`,
	}
)

const pointerFixture = `
struct PointerFixture {
  bool valid;
  double x, y;
  bool hasPointerPosition() const { return valid; }
  double lastPointerX() const { return x; }
  double lastPointerY() const { return y; }
};
`

type snippetGuard struct {
	relPath string
	snippet string
}

var trayAnchorGuards = []snippetGuard{
	{"src/shell/bar/widgets/tray_widget.cpp", "TrayMenuAnchor{.x = static_cast<float>(x), .y = static_cast<float>(y)}"},
	{"src/dbus/tray/tray_service.cpp", "m_menuToggleCallback(itemId, anchor);"},
	{"src/app/application_services.cpp", "m_trayMenu.toggleForItem(itemId, anchor);"},
	{"src/shell/tray/tray_menu.cpp", "m_anchor = anchor;"},
}

// BodyEnd finds the end index (exclusive) of the brace-delimited block starting at or after start,
// including an optional trailing semicolon. It skips // line comments and "..." / '...' literals.
func BodyEnd(text string, start int) (int, error) {
	if start < 0 || start > len(text) {
		return 0, fmt.Errorf("start offset %d out of range", start)
	}
	rel := strings.IndexByte(text[start:], '{')
	if rel < 0 {
		return 0, fmt.Errorf("opening brace not found")
	}

	depth := 0
	inLineComment := false
	var inString byte
	for i := start + rel; i < len(text); i++ {
		c := text[i]
		var nxt byte
		if i+1 < len(text) {
			nxt = text[i+1]
		}
		if inLineComment {
			if c == '\n' {
				inLineComment = false
			}
		} else if inString != 0 {
			if c == '\\' {
				i++
			} else if c == inString {
				inString = 0
			}
		} else if c == '/' && nxt == '/' {
			inLineComment = true
			i++
		} else if c == '"' || c == '\'' {
			inString = c
		} else if c == '{' {
			depth++
		} else if c == '}' {
			depth--
			if depth == 0 {
				end := i + 1
				if end < len(text) && text[end] == ';' {
					end++
				}
				return end, nil
			}
		}
	}
	return 0, fmt.Errorf("unbalanced braces")
}

// DefinitionStart walks backward from index over indented return-type / attribute lines.
func DefinitionStart(text string, index int) int {
	start := strings.LastIndexByte(text[:index], '\n') + 1
	for start > 0 {
		previousEnd := start - 1
		previousStart := strings.LastIndexByte(text[:previousEnd], '\n') + 1
		previous := text[previousStart:previousEnd]
		stripped := strings.TrimRightFunc(previous, unicode.IsSpace)
		isTypeLine := strings.HasPrefix(previous, "  ") &&
			stripped != "" &&
			!hasSuffixAny(stripped, ";", "{", "}", ")") &&
			!strings.HasPrefix(strings.TrimLeftFunc(stripped, unicode.IsSpace), "//")
		if !isTypeLine {
			break
		}
		start = previousStart
	}
	return start
}

func hasSuffixAny(s string, suffixes ...string) bool {
	for _, suf := range suffixes {
		if strings.HasSuffix(s, suf) {
			return true
		}
	}
	return false
}

// ExtractDefinition extracts a single definition matching pattern, requiring exactly one match.
func ExtractDefinition(text, pattern string) (string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return "", fmt.Errorf("compile %q: %w", pattern, err)
	}
	matches := re.FindAllStringIndex(text, -1)
	if len(matches) != 1 {
		return "", fmt.Errorf("Native geometry definition changed (%d matches): %q", len(matches), pattern)
	}
	line := matches[0][0]
	if text[line] == '\n' {
		line++
	}
	end, err := BodyEnd(text, line)
	if err != nil {
		return "", err
	}
	return text[DefinitionStart(text, line):end], nil
}

func sliceBetween(text, startMarker, endMarker string, searchEndAfterStart bool) (string, error) {
	start := strings.Index(text, startMarker)
	if start < 0 {
		return "", fmt.Errorf("marker not found: %q", startMarker)
	}
	endSearchFrom := 0
	if searchEndAfterStart {
		endSearchFrom = start
	}
	relEnd := strings.Index(text[endSearchFrom:], endMarker)
	if relEnd < 0 {
		return "", fmt.Errorf("marker not found: %q", endMarker)
	}
	end := endSearchFrom + relEnd
	if end < start {
		return "", fmt.Errorf("end marker %q appears before start marker %q", endMarker, startMarker)
	}
	return text[start:end], nil
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

func emitBarNamespace(b *strings.Builder, root, namespace string) error {
	barBytes, err := os.ReadFile(filepath.Join(root, "src/shell/bar/bar.cpp"))
	if err != nil {
		return err
	}
	bar := string(barBytes)

	reservedBytes, err := os.ReadFile(filepath.Join(root, "src/shell/bar/bar_reserved_zone.h"))
	if err != nil {
		return err
	}
	var reservedLines []string
	for _, line := range splitLines(string(reservedBytes)) {
		if !strings.HasPrefix(line, "#") {
			reservedLines = append(reservedLines, line)
		}
	}

	fmt.Fprintf(b, "namespace %s {\n", namespace)
	fmt.Fprintln(b, strings.Join(reservedLines, "\n"))

	constant := autoHideSlideExtraRe.FindString(bar)
	if constant == "" {
		return fmt.Errorf("Native hidden-slide constant changed")
	}
	fmt.Fprintln(b, constant)

	if !slidePredicateRe.MatchString(bar) {
		return fmt.Errorf("Native slide predicate changed")
	}
	fmt.Fprintln(b, "bool barConfigUsesSlideSurface(const BarConfig& cfg) noexcept { return cfg.isAutoHideEnabled(); }")
	fmt.Fprintln(b, "bool barSupportsSlideBehavior(const BarConfig& cfg) noexcept { return cfg.isAutoHideEnabled(); }")

	for _, pattern := range barGeometryPatterns {
		def, err := ExtractDefinition(bar, pattern)
		if err != nil {
			return err
		}
		fmt.Fprintln(b, def)
	}

	ipcStart := strings.Index(bar, "void Bar::setInstanceIpcVisible(")
	if ipcStart < 0 {
		return fmt.Errorf("void Bar::setInstanceIpcVisible( not found")
	}
	ipcEnd, err := BodyEnd(bar, ipcStart)
	if err != nil {
		return err
	}
	ipc := bar[ipcStart:ipcEnd]
	timing := ipcAnimateRe.FindAllStringSubmatch(ipc, -1)
	if len(timing) != 1 {
		return fmt.Errorf("Native explicit-IPC animation arguments changed")
	}
	duration, easing := timing[0][1], timing[0][2]
	fmt.Fprintf(b, "constexpr int ipcDuration(bool visible) { return %s; }\n", duration)
	fmt.Fprintf(b, "constexpr Easing ipcEasing(bool visible) { return %s; }\n", easing)
	fmt.Fprintln(b, "}")
	return nil
}

// ExtractBarGeometry emits the offline before/after C++ header for Noctalia bar geometry checks.
func ExtractBarGeometry(originalDir, patchedDir string) (string, error) {
	var b strings.Builder

	surfaceBytes, err := os.ReadFile(filepath.Join(originalDir, "lib/wayland/surface.h"))
	if err != nil {
		return "", err
	}
	inputRect, err := sliceBetween(string(surfaceBytes), "struct InputRect {", "struct SurfaceIdleProfileEntry", false)
	if err != nil {
		return "", err
	}
	fmt.Fprintln(&b, inputRect)

	paletteBytes, err := os.ReadFile(filepath.Join(originalDir, "lib/ui/palette.cpp"))
	if err != nil {
		return "", err
	}
	paletteFn, err := sliceBetween(string(paletteBytes), "ColorSpec colorSpecFromRole(", "ColorSpec fixedColorSpec(", false)
	if err != nil {
		return "", err
	}
	fmt.Fprintln(&b, paletteFn)

	if err := emitBarNamespace(&b, originalDir, "before"); err != nil {
		return "", err
	}
	if err := emitBarNamespace(&b, patchedDir, "after"); err != nil {
		return "", err
	}
	return b.String(), nil
}

// ExtractTrayAnchor emits the offline before/after C++ header for Noctalia tray menu anchor checks.
func ExtractTrayAnchor(originalDir, patchedDir string) (string, error) {
	var b strings.Builder

	headerBytes, err := os.ReadFile(filepath.Join(patchedDir, "src/dbus/tray/tray_service.h"))
	if err != nil {
		return "", err
	}
	anchorStruct, err := sliceBetween(string(headerBytes), "struct TrayMenuAnchor {", "struct TrayItemInfo", true)
	if err != nil {
		return "", err
	}
	fmt.Fprintln(&b, anchorStruct)
	fmt.Fprint(&b, pointerFixture)

	pair := []struct {
		namespace string
		root      string
	}{
		{"before", originalDir},
		{"after", patchedDir},
	}
	for _, entry := range pair {
		textBytes, err := os.ReadFile(filepath.Join(entry.root, "src/shell/tray/tray_menu.cpp"))
		if err != nil {
			return "", err
		}
		text := string(textBytes)
		if strings.Count(text, "  int anchorX = 0;") != 1 {
			return "", fmt.Errorf("Native menu anchor selection changed")
		}
		body, err := sliceBetween(text, "  int anchorX = 0;", "\n  auto inst =", true)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "namespace %s {\n", entry.namespace)
		fmt.Fprintln(&b, "TrayMenuAnchor select(std::optional<TrayMenuAnchor> m_anchor, PointerFixture* m_wayland) {")
		fmt.Fprintln(&b, body)
		fmt.Fprintln(&b, "return {.x = static_cast<float>(anchorX), .y = static_cast<float>(anchorY)}; }")
		fmt.Fprintln(&b, "}")
	}

	for _, guard := range trayAnchorGuards {
		data, err := os.ReadFile(filepath.Join(patchedDir, guard.relPath))
		if err != nil {
			return "", err
		}
		if strings.Count(string(data), guard.snippet) != 1 {
			return "", fmt.Errorf("Captured menu anchor forwarding changed: %s", guard.relPath)
		}
	}
	return b.String(), nil
}
