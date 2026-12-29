package noctaliaextract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFixtureFile(t *testing.T, root, relPath, content string) {
	t.Helper()
	full := filepath.Join(root, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", full, err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", full, err)
	}
}

func TestBodyEndSkipsCommentsAndStrings(t *testing.T) {
	src := `void foo() {
  // closing brace in comment: }
  const char* s = "not a } brace \"still in string }\"";
  char c = '}';
  if (true) {
    return;
  }
};
int after = 1;
`
	end, err := BodyEnd(src, 0)
	if err != nil {
		t.Fatalf("BodyEnd: %v", err)
	}
	got := src[:end]
	if !strings.HasSuffix(got, "};") {
		t.Fatalf("expected trailing }; got %q", got)
	}
	if strings.Contains(got, "int after") {
		t.Fatalf("BodyEnd ran past closing brace: %q", got)
	}

	if _, err := BodyEnd("void broken() { return;", 0); err == nil {
		t.Fatal("expected error for unbalanced braces")
	}
}

func TestDefinitionStartIncludesMultilineReturnType(t *testing.T) {
	src := `namespace x {
  // comment above
  int prev = 0;
  [[nodiscard]]
  static inline int
  myFunc(int a) {
    return a;
  }
}
`
	idx := strings.Index(src, "myFunc(int a)")
	start := DefinitionStart(src, idx)
	got := src[start : idx+len("myFunc(int a)")]
	want := "  [[nodiscard]]\n  static inline int\n  myFunc(int a)"
	if got != want {
		t.Fatalf("DefinitionStart:\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestExtractTrayAnchorAndSnippetGuard(t *testing.T) {
	orig := t.TempDir()
	patched := t.TempDir()

	writeFixtureFile(t, orig, "src/shell/tray/tray_menu.cpp", `void show() {
  int anchorX = 0;
  int anchorY = 0;
  auto inst = makeInst();
}
`)
	writeFixtureFile(t, patched, "src/dbus/tray/tray_service.h", `struct TrayMenuAnchor {
  float x = 0.f;
  float y = 0.f;
};
struct TrayItemInfo {};
`)
	writeFixtureFile(t, patched, "src/shell/tray/tray_menu.cpp", `void show() {
  m_anchor = anchor;
  int anchorX = 0;
  int anchorY = 0;
  if (m_anchor) { anchorX = static_cast<int>(m_anchor->x); anchorY = static_cast<int>(m_anchor->y); }
  auto inst = makeInst();
}
`)
	writeFixtureFile(t, patched, "src/shell/bar/widgets/tray_widget.cpp", "TrayMenuAnchor{.x = static_cast<float>(x), .y = static_cast<float>(y)}\n")
	writeFixtureFile(t, patched, "src/dbus/tray/tray_service.cpp", "m_menuToggleCallback(itemId, anchor);\n")
	writeFixtureFile(t, patched, "src/app/application_services.cpp", "m_trayMenu.toggleForItem(itemId, anchor);\n")

	out, err := ExtractTrayAnchor(orig, patched)
	if err != nil {
		t.Fatalf("ExtractTrayAnchor: %v", err)
	}
	for _, want := range []string{
		"struct TrayMenuAnchor {",
		"struct PointerFixture {",
		"namespace before {",
		"namespace after {",
		"if (m_anchor)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}

	// Duplicate snippet must fail the guard.
	writeFixtureFile(t, patched, "src/dbus/tray/tray_service.cpp", "m_menuToggleCallback(itemId, anchor);\nm_menuToggleCallback(itemId, anchor);\n")
	if _, err := ExtractTrayAnchor(orig, patched); err == nil {
		t.Fatal("expected error for duplicated forwarding snippet")
	}
}

func TestExtractBarGeometry(t *testing.T) {
	makeTree := func(dir string, extraPx string, gutterName string, durationExpr string) {
		writeFixtureFile(t, dir, "lib/wayland/surface.h", `struct InputRect { int x, y, w, h; };
struct SurfaceIdleProfileEntry {};
`)
		writeFixtureFile(t, dir, "lib/ui/palette.cpp", `ColorSpec colorSpecFromRole(int r) { return {}; }
ColorSpec fixedColorSpec() { return {}; }
`)
		writeFixtureFile(t, dir, "src/shell/bar/bar_reserved_zone.h", `#pragma once
#include <cstdint>
struct ReservedZone { int px; };
`)
		writeFixtureFile(t, dir, "src/shell/bar/bar.cpp", `namespace {
constexpr float kAutoHideSlideExtraPx = `+extraPx+`;
  bool barUsesSlide(const BarConfig& cfg) noexcept { return cfg.isAutoHideEnabled(); }
  [[nodiscard]] int `+gutterName+`(const BarConfig& cfg) { return 0; }
  struct BarVisualGeometry { int a; };
  struct BarSurfaceSpec { int b; };
  BarSurfaceSpec computeBarSurfaceSpec(int x) { return {x}; }
  int
  barInnerSurfaceExtension(const BarConfig& cfg) { return 0; }
  BarVisualGeometry computeBarVisualGeometry(int x) { return {x}; }
  InputRect barContentInputRegion(int x) { return {x, 0, 0, 0}; }
  std::pair<float, float> computeAutoHideHiddenDelta(int x) { return {0.f, 0.f}; }
}
void Bar::setInstanceIpcVisible(bool visible) {
  instance.animations.animate(
      current,
      target,
      `+durationExpr+`,
      Easing::EaseOut,
      {});
}
`)
	}

	orig := t.TempDir()
	patched := t.TempDir()
	makeTree(orig, "12.0f", "barAutoHideEdgeGutter", "visible ? 120 : 180")
	makeTree(patched, "24.0f", "barSurfaceEdgeGutter", "visible ? 100 : 150")

	out, err := ExtractBarGeometry(orig, patched)
	if err != nil {
		t.Fatalf("ExtractBarGeometry: %v", err)
	}
	for _, want := range []string{
		"struct InputRect {",
		"ColorSpec colorSpecFromRole(",
		"namespace before {",
		"namespace after {",
		"kAutoHideSlideExtraPx = 12.0f;",
		"kAutoHideSlideExtraPx = 24.0f;",
		"barAutoHideEdgeGutter",
		"barSurfaceEdgeGutter",
		"constexpr int ipcDuration(bool visible) { return visible ? 120 : 180; }",
		"constexpr int ipcDuration(bool visible) { return visible ? 100 : 150; }",
		"constexpr Easing ipcEasing(bool visible) { return Easing::EaseOut; }",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "#pragma once") || strings.Contains(out, "#include") {
		t.Fatalf("preprocessor lines should be stripped:\n%s", out)
	}
}
