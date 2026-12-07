package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvePath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "absolute", raw: filepath.Join(root, "alt.yaml"), want: filepath.Join(root, "alt.yaml")},
		{name: "relative", raw: "./ci/config.yaml", want: filepath.Join(cwd, "ci", "config.yaml")},
		{name: "relative parent", raw: "../alt.yaml", want: filepath.Join(filepath.Dir(cwd), "alt.yaml")},
		{name: "tilde with slash", raw: "~/alt.yaml", want: filepath.Join(root, "alt.yaml")},
		{name: "tilde alone", raw: "~", want: root},
		{name: "surrounding whitespace", raw: "  ./ci/config.yaml  ", want: filepath.Join(cwd, "ci", "config.yaml")},
		{name: "tilde user stays literal", raw: "~root/alt.yaml", want: filepath.Join(cwd, "~root", "alt.yaml")},
		{name: "environment variable stays literal", raw: "$HOME/alt.yaml", want: filepath.Join(cwd, "$HOME", "alt.yaml")},
		{name: "current directory", raw: ".", want: cwd},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ResolvePath(test.raw)
			if err != nil {
				t.Fatalf("ResolvePath(%q) error: %v", test.raw, err)
			}
			if got != test.want {
				t.Errorf("ResolvePath(%q) = %q, want %q", test.raw, got, test.want)
			}
		})
	}
}

func TestResolvePathRejectsEmptyPath(t *testing.T) {
	for _, raw := range []string{"", "   ", "\t\n"} {
		t.Run(raw, func(t *testing.T) {
			if _, err := ResolvePath(raw); err == nil {
				t.Fatalf("ResolvePath(%q) returned no error", raw)
			} else if !strings.Contains(err.Error(), "config path is empty") {
				t.Fatalf("ResolvePath(%q) error = %v, want mention of empty config path", raw, err)
			}
		})
	}
}

func TestResolvePathRequiresHomeForTilde(t *testing.T) {
	t.Setenv("HOME", "")

	if _, err := ResolvePath("~/alt.yaml"); err == nil {
		t.Fatal("ResolvePath returned no error without a resolvable home directory")
	} else if !strings.Contains(err.Error(), "resolve home directory") {
		t.Fatalf("ResolvePath error = %v, want mention of the home directory", err)
	}
}
