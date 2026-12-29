package noctaliacheck

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"nixos-config/tools/prepare"
)

var gtkSourceTokenRe = regexp.MustCompile(`colors\.([a-z_0-9]+)\.default\.hex`)

type gtkSourceColor struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type gtkSourceScheme struct {
	ID     string           `xml:"id,attr"`
	Name   string           `xml:"_name,attr"`
	Colors []gtkSourceColor `xml:"color"`
	Styles []struct{}       `xml:"style"`
}

func parseGtkSourceXML(data []byte) (gtkSourceScheme, error) {
	var scheme gtkSourceScheme
	if err := xml.Unmarshal(data, &scheme); err != nil {
		return scheme, err
	}
	return scheme, nil
}

type gtkSourceProbeResult struct {
	Name       string  `json:"name"`
	Foreground *string `json:"foreground"`
	Background *string `json:"background"`
}

type gtkSourceFixture struct {
	root        string
	output      string
	search      string
	template    string
	noctaliaBin string
	probeBin    string
	env         []string
}

func newGtkSourceFixture() (*gtkSourceFixture, error) {
	root, err := os.MkdirTemp("", "gtksource-*")
	if err != nil {
		return nil, err
	}
	output := filepath.Join(root, "state/stylix.xml")
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	search := filepath.Join(root, "styles")
	if err := os.MkdirAll(search, 0o755); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	if err := os.Symlink(output, filepath.Join(search, "stylix.xml")); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	env := cloneEnv([]string{"DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "NOCTALIA_CONFIG_HOME", "NOCTALIA_STATE_HOME"}, nil, map[string]string{
		"HOME":            root,
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_STATE_HOME":  filepath.Join(root, "state"),
	})
	return &gtkSourceFixture{
		root:        root,
		output:      output,
		search:      search,
		template:    os.Getenv("GTKSOURCE_TEMPLATE"),
		noctaliaBin: os.Getenv("NOCTALIA_BIN"),
		probeBin:    os.Getenv("GTKSOURCE_PROBE"),
		env:         env,
	}, nil
}

func (f *gtkSourceFixture) close() { os.RemoveAll(f.root) }

func (f *gtkSourceFixture) render(palette map[string]string, mode string) (gtkSourceScheme, error) {
	rendered, err := renderNoctaliaTheme(f.noctaliaBin, f.template, f.output, mode, palette, gtkSourceTokenRe, f.env, f.root)
	if err != nil {
		return gtkSourceScheme{}, err
	}
	return parseGtkSourceXML([]byte(rendered))
}

func (f *gtkSourceFixture) probe(major string) (gtkSourceProbeResult, error) {
	libPath := os.Getenv("GTKSOURCE" + major + "_LIB")
	stdout, stderr, code, err := runCmd(15*time.Second, f.probeBin, []string{libPath, f.search}, f.env, "", "")
	if err != nil || code != 0 {
		return gtkSourceProbeResult{}, fmt.Errorf("gtksourceview %s probe failed (%d, %v): %s", major, code, err, stderr)
	}
	var res gtkSourceProbeResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		return res, fmt.Errorf("parse gtksourceview probe output %q: %w", stdout, err)
	}
	return res, nil
}

func runGtkSourceviewTheme() error {
	// 1. Preserved syntax style definitions and legacy scheme id.
	tplBytes, err := os.ReadFile(os.Getenv("GTKSOURCE_TEMPLATE"))
	if err != nil {
		return err
	}
	tplScheme, err := parseGtkSourceXML(tplBytes)
	if err != nil {
		return err
	}
	if tplScheme.ID != "stylix" || tplScheme.Name != "Noctalia" || len(tplScheme.Colors) != 16 || len(tplScheme.Styles) <= 50 {
		return fmt.Errorf("unexpected template scheme metadata: id=%q name=%q colors=%d styles=%d",
			tplScheme.ID, tplScheme.Name, len(tplScheme.Colors), len(tplScheme.Styles))
	}
	for i, c := range tplScheme.Colors {
		want := fmt.Sprintf("base%02X", i)
		if c.Name != want {
			return fmt.Errorf("color[%d] name mismatch: got %q want %q", i, c.Name, want)
		}
	}

	// 2. Two palettes and modes render valid XML color definitions.
	{
		f, err := newGtkSourceFixture()
		if err != nil {
			return err
		}
		defer f.close()
		for _, palette := range []map[string]string{
			{"dark": "#123456", "light": "#d0e0f0"},
			{"dark": "#653412", "light": "#f0e0d0"},
		} {
			for mode, expected := range palette {
				scheme, err := f.render(palette, mode)
				if err != nil {
					return err
				}
				if len(scheme.Colors) != 16 || len(scheme.Styles) <= 50 {
					return fmt.Errorf("rendered scheme counts mismatch: colors=%d styles=%d", len(scheme.Colors), len(scheme.Styles))
				}
				for _, c := range scheme.Colors {
					if c.Value != expected {
						return fmt.Errorf("color %s value mismatch: got %q want %q", c.Name, c.Value, expected)
					}
				}
			}
		}
	}

	// 3. Real GtkSourceView 4 & 5 load current colors by legacy id.
	{
		f, err := newGtkSourceFixture()
		if err != nil {
			return err
		}
		defer f.close()
		palette := map[string]string{"dark": "#123456", "light": "#d0e0f0"}
		for mode, expected := range palette {
			if _, err := f.render(palette, mode); err != nil {
				return err
			}
			for _, major := range []string{"4", "5"} {
				res, err := f.probe(major)
				if err != nil {
					return err
				}
				if res.Name != "Noctalia" || res.Foreground == nil || *res.Foreground != expected ||
					res.Background == nil || *res.Background != expected {
					return fmt.Errorf("gtksourceview %s (%s) mismatch: %+v want %s", major, mode, res, expected)
				}
			}
		}
	}

	// 4. All versioned lookup links point to one mutable state file.
	{
		linksRaw, err := os.ReadFile(os.Getenv("GTKSOURCE_LINKS"))
		if err != nil {
			return err
		}
		var links []string
		if err := json.Unmarshal(linksRaw, &links); err != nil {
			return err
		}
		if len(links) != 4 {
			return fmt.Errorf("expected 4 gtksourceview links, got %d", len(links))
		}
		wantTarget := os.Getenv("MANAGED_STATE_HOME") + "/noctalia/gtksourceview/stylix.xml"
		for _, link := range links {
			target, err := os.Readlink(link)
			if err != nil || target != wantTarget {
				return fmt.Errorf("gtksourceview link %s -> %q, want %q (%v)", link, target, wantTarget, err)
			}
		}
	}

	// 5. Rendering and parser never write editor preferences.
	{
		f, err := newGtkSourceFixture()
		if err != nil {
			return err
		}
		defer f.close()
		pref := filepath.Join(f.root, "config/gedit/preferences")
		if err := os.MkdirAll(filepath.Dir(pref), 0o755); err != nil {
			return err
		}
		orig := "scheme=stylix\nunrelated=keep\n"
		if err := os.WriteFile(pref, []byte(orig), 0o644); err != nil {
			return err
		}
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		if _, err := f.probe("5"); err != nil {
			return err
		}
		after, err := os.ReadFile(pref)
		if err != nil || string(after) != orig {
			return fmt.Errorf("gedit preferences modified: %q", string(after))
		}
	}

	// 6. Bootstrap and protected output remain loadable.
	{
		f, err := newGtkSourceFixture()
		if err != nil {
			return err
		}
		defer f.close()
		placeholder := `<style-scheme id="stylix" _name="Noctalia" version="1.0"></style-scheme>`
		backup := filepath.Join(f.root, "original.xml")
		if _, err := prepare.Prepare(f.output, backup, placeholder); err != nil {
			return err
		}
		res, err := f.probe("5")
		if err != nil || res.Name != "Noctalia" {
			return fmt.Errorf("bootstrap scheme failed: %+v (%v)", res, err)
		}
		if _, err := f.render(map[string]string{"dark": "#123456", "light": "#d0e0f0"}, "dark"); err != nil {
			return err
		}
		before, err := os.ReadFile(f.output)
		if err != nil {
			return err
		}
		if err := os.Chmod(f.output, 0o444); err != nil {
			return err
		}
		seeded, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || !seeded {
			return fmt.Errorf("expected readonly xml to be re-seeded (seeded=%v err=%v)", seeded, err)
		}
		bakBytes, err := os.ReadFile(backup)
		if err != nil || string(bakBytes) != string(before) {
			return fmt.Errorf("backup contents mismatch")
		}
		seeded2, err := prepare.Prepare(f.output, backup, "unused")
		if err != nil || seeded2 {
			return fmt.Errorf("expected second prepare to skip (seeded=%v err=%v)", seeded2, err)
		}
		res4, err := f.probe("4")
		if err != nil || res4.Background == nil || *res4.Background != "#123456" {
			return fmt.Errorf("gtksourceview 4 post-prepare mismatch: %+v (%v)", res4, err)
		}
	}

	_ = strings.TrimSpace
	return nil
}
