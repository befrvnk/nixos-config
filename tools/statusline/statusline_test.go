package statusline

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Golden fixtures were captured from the Python implementation with
// GIT_PATH=/nonexistent inside a directory whose basename is "golden-cwd".
// checks.<system>.runtime-tools-statusline-conformance keeps the Python
// script pinned to the same goldens while the migration runs.
func TestRenderGolden(t *testing.T) {
	paths, err := filepath.Glob("testdata/input/*.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no golden fixtures found")
	}

	type fixture struct {
		name string
		data []byte
	}
	fixtures := make([]fixture, 0, len(paths))
	goldenDir, err := filepath.Abs("testdata/golden")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fixtures = append(fixtures, fixture{filepath.Base(path), data})
	}

	if err := os.Chdir("testdata/golden-cwd"); err != nil {
		t.Fatal(err)
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			want, err := os.ReadFile(filepath.Join(goldenDir, fx.name+".out"))
			if err != nil {
				t.Fatal(err)
			}
			got := Render(fx.data, "/nonexistent") + "\n"
			if !bytes.Equal([]byte(got), want) {
				t.Errorf("Render(%s) mismatch\n got: %q\nwant: %q", fx.name, got, want)
			}
		})
	}
}

func TestGitInfo(t *testing.T) {
	orig := gitCommand
	defer func() { gitCommand = orig }()

	fake := errors.New("command failed")
	cases := []struct {
		name              string
		branch, statusOut []byte
		branchErr, status bool
		want              string
	}{
		{"clean repo", []byte("main\n"), nil, false, false, " " + green + "main" + reset},
		{"dirty repo", []byte("main\n"), []byte(" M file\n"), false, false, " " + yellow + "main*" + reset},
		{"padded branch", []byte("  main  \n"), nil, false, false, " " + green + "main" + reset},
		{"detached head", []byte("\n"), nil, false, false, ""},
		{"branch fails", nil, nil, true, false, ""},
		{"status fails", []byte("main\n"), nil, false, true, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gitCommand = func(_ string, args ...string) ([]byte, error) {
				if args[0] == "branch" {
					if tc.branchErr {
						return nil, fake
					}
					return tc.branch, nil
				}
				if tc.status {
					return nil, fake
				}
				return tc.statusOut, nil
			}
			if got := gitInfo("git"); got != tc.want {
				t.Errorf("gitInfo = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestFormatTokens(t *testing.T) {
	cases := map[int]string{
		0:     "0",
		999:   "999",
		1000:  "1k",
		62000: "62k",
	}
	for in, want := range cases {
		if got := formatTokens(in); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestColorForPercent(t *testing.T) {
	cases := map[int]string{
		0:   green,
		49:  green,
		50:  yellow,
		74:  yellow,
		75:  red,
		89:  red,
		90:  boldRed,
		100: boldRed,
	}
	for in, want := range cases {
		if got := colorForPercent(in); got != want {
			t.Errorf("colorForPercent(%d) = %q, want %q", in, got, want)
		}
	}
}
