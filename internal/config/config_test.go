package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateProviderType(t *testing.T) {
	c := &Config{Dirs: map[string]string{}, Skills: []Repository{{Repo: "r", Provider: &Provider{Type: "gitlab"}}}}
	if err := Validate(c); err == nil {
		t.Fatal("expected error")
	}
}

func TestBaseURLGithubRejected(t *testing.T) {
	c := &Config{Dirs: map[string]string{}, Skills: []Repository{{Repo: "r", Provider: &Provider{Type: "github", BaseURL: "https://x"}}}}
	if err := Validate(c); err == nil {
		t.Fatal("expected error")
	}
}

func TestWriteExampleRefusesOverwrite(t *testing.T) {
	dir, _ := os.MkdirTemp("", "cfg")
	path := filepath.Join(dir, "config.yaml")
	if err := WriteExample(path); err != nil {
		t.Fatal(err)
	}
	if err := WriteExample(path); err == nil {
		t.Fatal("expected refusal")
	}
}

func TestWriteExampleGeneratesValidYAML(t *testing.T) {
	dir, _ := os.MkdirTemp("", "cfg")
	path := filepath.Join(dir, "config.yaml")
	if err := WriteExample(path); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("generated example did not parse: %v", err)
	}
	if cfg.Dirs["pi"] == "" {
		t.Error("expected pi dir in generated config")
	}
}

func TestValidateAcceptsKnownInstallModes(t *testing.T) {
	for _, mode := range []string{"", InstallModeUniversalOnly, InstallModeAgentSpecific} {
		c := &Config{InstallMode: mode, Dirs: map[string]string{"pi": "/tmp/pi"}}
		if err := Validate(c); err != nil {
			t.Errorf("mode %q: unexpected error: %v", mode, err)
		}
	}
}

func TestValidateRejectsUnknownInstallMode(t *testing.T) {
	c := &Config{InstallMode: "all", Dirs: map[string]string{"pi": "/tmp/pi"}}
	err := Validate(c)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"all", InstallModeUniversalOnly, InstallModeAgentSpecific} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestValidateRejectsEmptyExcludedDirEntry(t *testing.T) {
	c := &Config{
		Dirs:   map[string]string{"pi": "/tmp/pi"},
		Skills: []Repository{{Repo: "r", Skills: []SkillEntry{{Name: "a", ExcludedDirs: []string{"  "}}}}},
	}
	if err := Validate(c); err == nil {
		t.Fatal("expected error")
	}
}

func TestValidateTargetGraphRejectsUnknownExcludedDir(t *testing.T) {
	c := &Config{
		InstallMode: InstallModeAgentSpecific,
		Dirs:        map[string]string{"pi": "/tmp/pi"},
		Skills:      []Repository{{Repo: "r", Skills: []SkillEntry{{Name: "a", ExcludedDirs: []string{"claude"}}}}},
	}
	err := ValidateTargetGraph(c)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"a", "claude", "pi"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestLoadParsesInstallModeAndExcludedDirs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	body := `install_mode: universal-only
dirs:
  pi: ~/.pi/agent/skills
skills:
  - repo: owner/repo
    skills:
      - name: skill-a
        excluded_dirs:
          - pi
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.InstallMode != InstallModeUniversalOnly {
		t.Errorf("install mode = %q", cfg.InstallMode)
	}
	if got := cfg.Skills[0].Skills[0].ExcludedDirs; len(got) != 1 || got[0] != "pi" {
		t.Errorf("excluded dirs = %v", got)
	}
}

func TestExampleConfigDocumentsInstallMode(t *testing.T) {
	example := ExampleConfig()
	for _, want := range []string{"install_mode", InstallModeUniversalOnly, InstallModeAgentSpecific, "excluded_dirs"} {
		if !strings.Contains(example, want) {
			t.Errorf("example config does not mention %q", want)
		}
	}
}
