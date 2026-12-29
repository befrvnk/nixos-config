package simpletoml

import (
	"reflect"
	"testing"
)

func TestParseBasicFeatures(t *testing.T) {
	input := `
# Top-level comment
title = "noctalia\n\"greeter\""
raw = 'literal\path'
enabled = true
disabled = false
count = 42
ratio = 3.5
tags = ["a", 'b', 1, 2.5, true,] # trailing comment

[auth]
allow_empty_password = false

[a.b]
"quoted.key" = "val"
dotted.inner = 7
`
	got, err := Parse(input)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	want := map[string]any{
		"title":    "noctalia\n\"greeter\"",
		"raw":      `literal\path`,
		"enabled":  true,
		"disabled": false,
		"count":    int64(42),
		"ratio":    float64(3.5),
		"tags":     []any{"a", "b", int64(1), float64(2.5), true},
		"auth": map[string]any{
			"allow_empty_password": false,
		},
		"a": map[string]any{
			"b": map[string]any{
				"quoted.key": "val",
				"dotted": map[string]any{
					"inner": int64(7),
				},
			},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}
}

func TestParseRejectsErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{"duplicate table", "[a]\nx=1\n[a]\ny=2\n"},
		{"duplicate key", "x=1\nx=2\n"},
		{"type collision", "a=1\n[a]\nx=2\n"},
		{"malformed line", "this is [invalid"},
		{"unterminated basic string", `x = "abc`},
		{"unterminated literal string", "x = 'abc"},
		{"unterminated array", "x = [1, 2"},
		{"trailing garbage", "x = 1 garbage"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse(tc.input); err == nil {
				t.Fatalf("expected error for %s (%q)", tc.name, tc.input)
			}
		})
	}
}
