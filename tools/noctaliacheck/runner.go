package noctaliacheck

import (
	"fmt"
	"io"
	"strings"
	"time"
)

// Suite represents one self-contained Noctalia verification suite.
type Suite struct {
	Name string
	Run  func() error
}

// AllSuites returns every migrated Noctalia verification suite in deterministic order.
func AllSuites() []Suite {
	return []Suite{
		{Name: "atuin_nushell", Run: runAtuinNushell},
		{Name: "bar_style", Run: runBarStyle},
		{Name: "btop_theme", Run: runBtopTheme},
		{Name: "emacs_theme", Run: runEmacsTheme},
		{Name: "fzf_theme", Run: runFzfTheme},
		{Name: "ghostty_theme", Run: runGhosttyTheme},
		{Name: "gtk_theme", Run: runGtkTheme},
		{Name: "gtksourceview_theme", Run: runGtkSourceviewTheme},
		{Name: "lazygit_theme", Run: runLazygitTheme},
		{Name: "lockscreen_policy", Run: runLockscreenPolicy},
		{Name: "nushell_theme", Run: runNushellTheme},
		{Name: "osd_controls", Run: runOSDControls},
		{Name: "overview_ensure", Run: runOverviewEnsure},
		{Name: "qt_theme", Run: runQtTheme},
		{Name: "starship_theme", Run: runStarshipTheme},
		{Name: "vicinae_theme", Run: runVicinaeTheme},
		{Name: "vscode_theme", Run: runVscodeTheme},
		{Name: "wallpaper_mode", Run: runWallpaperMode},
		{Name: "xresources_theme", Run: runXresourcesTheme},
		{Name: "zed_theme", Run: runZedTheme},
		{Name: "zen_theme", Run: runZenTheme},
	}
}

// RunAll executes all registered suites, or those matching filter when non-empty.
func RunAll(filter string, out io.Writer) error {
	var ran int
	var failed []string
	for _, s := range AllSuites() {
		if filter != "" && s.Name != filter && !strings.Contains(s.Name, filter) {
			continue
		}
		ran++
		start := time.Now()
		if err := s.Run(); err != nil {
			fmt.Fprintf(out, "FAIL %s (%s): %v\n", s.Name, time.Since(start).Round(time.Millisecond), err)
			failed = append(failed, fmt.Sprintf("%s: %v", s.Name, err))
		} else {
			fmt.Fprintf(out, "PASS %s (%s)\n", s.Name, time.Since(start).Round(time.Millisecond))
		}
	}
	if ran == 0 {
		return fmt.Errorf("no suites matched filter %q", filter)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d/%d suites failed:\n  %s", len(failed), ran, strings.Join(failed, "\n  "))
	}
	return nil
}
