package noctaliacheck

import "testing"

func TestParseINI(t *testing.T) {
	input := `
# comment
[ColorScheme]
active_colors = #111111, #222222
inactive_colors = #333333
; semicolon comment
`
	got := parseINI(input)
	if got["ColorScheme"]["active_colors"] != "#111111, #222222" {
		t.Fatalf("unexpected active_colors: %q", got["ColorScheme"]["active_colors"])
	}
	if got["ColorScheme"]["inactive_colors"] != "#333333" {
		t.Fatalf("unexpected inactive_colors: %q", got["ColorScheme"]["inactive_colors"])
	}
}

func TestParseGtkSourceXML(t *testing.T) {
	input := `<style-scheme id="stylix" _name="Noctalia" version="1.0">
  <color name="base00" value="#123456"/>
  <style name="text" foreground="base00"/>
</style-scheme>`
	s, err := parseGtkSourceXML([]byte(input))
	if err != nil {
		t.Fatalf("parseGtkSourceXML: %v", err)
	}
	if s.ID != "stylix" || s.Name != "Noctalia" || len(s.Colors) != 1 || s.Colors[0].Value != "#123456" || len(s.Styles) != 1 {
		t.Fatalf("unexpected scheme: %+v", s)
	}
}
