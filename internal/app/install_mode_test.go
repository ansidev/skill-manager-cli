package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runCLI executes the CLI against a buffer and returns its combined output.
func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	application := New("1.0.0", "test")
	var output bytes.Buffer
	application.Writer = &output
	application.ErrWriter = &output
	application.Reader = strings.NewReader("")
	err := application.Run(append([]string{"skill"}, args...))
	return output.String(), err
}

// modeFixture creates a local repository with one skill, a temporary HOME, and
// two configured target directories.
type modeFixture struct {
	repo   string
	pi     string
	claude string
	home   string
}

func newModeFixture(t *testing.T) modeFixture {
	t.Helper()
	root := t.TempDir()
	fixture := modeFixture{
		repo:   filepath.Join(root, "repo"),
		pi:     filepath.Join(root, "pi-skills"),
		claude: filepath.Join(root, "claude-skills"),
		home:   filepath.Join(root, "home"),
	}
	writeFile(t, filepath.Join(fixture.repo, "skills", "demo", "SKILL.md"), "# demo\n")
	t.Setenv("HOME", fixture.home)
	t.Chdir(root)
	return fixture
}

// writeConfig writes a config.yaml describing one local repository whose single
// skill optionally excludes directories.
func (f modeFixture) writeConfig(t *testing.T, mode string, excluded []string) {
	t.Helper()
	modeLine := ""
	if mode != "" {
		modeLine = "install_mode: " + mode + "\n"
	}
	excludedBlock := ""
	if len(excluded) > 0 {
		excludedBlock = "\n        excluded_dirs:\n"
		for _, name := range excluded {
			excludedBlock += "          - " + name + "\n"
		}
	}
	contents := fmt.Sprintf("%sdirs:\n  pi: %s\n  claude: %s\nskills:\n  - repo: %s\n    provider:\n      type: local\n    skills:\n      - name: demo%s", modeLine, f.pi, f.claude, f.repo, excludedBlock)
	writeFile(t, filepath.Join(".", "config.yaml"), contents)
}

func (f modeFixture) storePath() string {
	return filepath.Join(f.home, ".agents", "skills", "demo")
}

func TestInstallUniversalOnlyCreatesNoLinks(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "universal-only", nil)

	output, err := runCLI(t, "install", "-y")
	if err != nil {
		t.Fatalf("install returned error: %v\n%s", err, output)
	}
	assertFileExists(t, filepath.Join(fixture.storePath(), "SKILL.md"))
	assertPathMissing(t, filepath.Join(fixture.pi, "demo"))
	assertPathMissing(t, filepath.Join(fixture.claude, "demo"))
	assertOutputContains(t, output, "demo (installed)")
}

func TestInstallAgentSpecificSkipsExcludedDir(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", []string{"pi"})

	output, err := runCLI(t, "install", "-y")
	if err != nil {
		t.Fatalf("install returned error: %v\n%s", err, output)
	}
	assertPathMissing(t, filepath.Join(fixture.pi, "demo"))
	assertLinkTarget(t, filepath.Join(fixture.claude, "demo"), fixture.storePath())
}

func TestInstallDefaultModeLinksEveryConfiguredDir(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "", nil)

	output, err := runCLI(t, "install", "-y")
	if err != nil {
		t.Fatalf("install returned error: %v\n%s", err, output)
	}
	assertLinkTarget(t, filepath.Join(fixture.pi, "demo"), fixture.storePath())
	assertLinkTarget(t, filepath.Join(fixture.claude, "demo"), fixture.storePath())
}

func TestInstallModeFlagOverridesConfiguredMode(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "universal-only", nil)

	if _, err := runCLI(t, "install", "-y", "--install-mode", "agent-specific"); err != nil {
		t.Fatalf("install with override returned error: %v", err)
	}
	assertLinkTarget(t, filepath.Join(fixture.pi, "demo"), fixture.storePath())
	assertLinkTarget(t, filepath.Join(fixture.claude, "demo"), fixture.storePath())
}

func TestInstallRejectsUnknownModeFlagBeforeMutating(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "", nil)

	_, err := runCLI(t, "install", "-y", "--install-mode", "all")
	if err == nil {
		t.Fatal("unknown --install-mode returned nil error")
	}
	for _, want := range []string{"all", "universal-only", "agent-specific"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
	assertPathMissing(t, fixture.storePath())
}

func TestLoadRejectsUnknownConfiguredMode(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "all", nil)

	if _, err := runCLI(t, "install", "-y"); err == nil {
		t.Fatal("invalid install_mode returned nil error")
	}
	assertPathMissing(t, fixture.storePath())
}

func TestLoadRejectsUnknownExcludedDir(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", []string{"codex"})

	_, err := runCLI(t, "install", "-y")
	if err == nil {
		t.Fatal("unknown excluded_dirs entry returned nil error")
	}
	for _, want := range []string{"codex", "pi", "claude"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestInstallDryRunReportsModeAndTargets(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", nil)

	output, err := runCLI(t, "install", "-y", "--dry-run")
	if err != nil {
		t.Fatalf("dry-run returned error: %v\n%s", err, output)
	}
	assertOutputContains(t, output,
		"Target mode: agent-specific (from config.yaml install_mode)",
		"would link: "+filepath.Join(fixture.pi, "demo"),
		"would link: "+filepath.Join(fixture.claude, "demo"),
	)
	assertPathMissing(t, fixture.storePath())
	assertPathMissing(t, filepath.Join(fixture.pi, "demo"))
}

func TestInstallDryRunUniversalOnlyReportsNoTargets(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "universal-only", nil)

	output, err := runCLI(t, "install", "-y", "--dry-run")
	if err != nil {
		t.Fatalf("dry-run returned error: %v\n%s", err, output)
	}
	assertOutputContains(t, output,
		"Target mode: universal-only (from config.yaml install_mode)",
		"no target directories (store copy only)",
	)
	assertPathMissing(t, fixture.storePath())
}

func TestInstallDryRunStatesDefaultMode(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "", nil)

	output, err := runCLI(t, "install", "-y", "--dry-run")
	if err != nil {
		t.Fatalf("dry-run returned error: %v\n%s", err, output)
	}
	assertOutputContains(t, output, "Target mode: agent-specific (default)")
}

func TestReinstallReportsStaleLinkFromExcludedDir(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", nil)
	if _, err := runCLI(t, "install", "-y"); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}
	assertLinkTarget(t, filepath.Join(fixture.pi, "demo"), fixture.storePath())

	fixture.writeConfig(t, "agent-specific", []string{"pi"})
	output, err := runCLI(t, "install", "-y")
	if err != nil {
		t.Fatalf("reinstall returned error: %v\n%s", err, output)
	}
	assertLinkTarget(t, filepath.Join(fixture.pi, "demo"), fixture.storePath())
	assertOutputContains(t, output, "stale symlink (excluded by mode): "+filepath.Join(fixture.pi, "demo"))
}

func TestReinstallPruneRemovesStaleLink(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", nil)
	if _, err := runCLI(t, "install", "-y"); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}

	fixture.writeConfig(t, "agent-specific", []string{"pi"})
	output, err := runCLI(t, "install", "-y", "--prune")
	if err != nil {
		t.Fatalf("prune install returned error: %v\n%s", err, output)
	}
	assertPathMissing(t, filepath.Join(fixture.pi, "demo"))
	assertLinkTarget(t, filepath.Join(fixture.claude, "demo"), fixture.storePath())
	assertOutputContains(t, output, "symlink deleted: "+filepath.Join(fixture.pi, "demo"))
}

func TestPrunePreservesUserOwnedPath(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", nil)
	if _, err := runCLI(t, "install", "-y"); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}

	userPath := filepath.Join(fixture.pi, "demo")
	if err := os.Remove(userPath); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(userPath, "SKILL.md"), "# user owned\n")

	fixture.writeConfig(t, "agent-specific", []string{"pi"})
	if _, err := runCLI(t, "install", "-y", "--prune"); err != nil {
		t.Fatalf("prune install returned error: %v", err)
	}
	assertFileExists(t, filepath.Join(userPath, "SKILL.md"))
}

func TestUninstallUniversalOnlyRemovesOnlyStore(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", nil)
	if _, err := runCLI(t, "install", "-y"); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}

	fixture.writeConfig(t, "universal-only", nil)
	output, err := runCLI(t, "uninstall", "-y", "--prune")
	if err != nil {
		t.Fatalf("uninstall returned error: %v\n%s", err, output)
	}
	assertPathMissing(t, fixture.storePath())
	assertPathMissing(t, filepath.Join(fixture.pi, "demo"))
	assertPathMissing(t, filepath.Join(fixture.claude, "demo"))
}

func TestUninstallReportsLeftoverLinkWithoutPrune(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "agent-specific", nil)
	if _, err := runCLI(t, "install", "-y"); err != nil {
		t.Fatalf("initial install failed: %v", err)
	}

	output, err := runCLI(t, "uninstall", "-y", "--agents", "pi")
	if err == nil {
		t.Fatalf("uninstall leaving a link returned nil error\n%s", output)
	}
	assertOutputContains(t, output, filepath.Join(fixture.claude, "demo"))
	assertLinkTarget(t, filepath.Join(fixture.claude, "demo"), fixture.storePath())
}

func TestApplyHonorsConfiguredMode(t *testing.T) {
	fixture := newModeFixture(t)
	fixture.writeConfig(t, "universal-only", nil)

	if _, err := runCLI(t, "apply", "-y"); err != nil {
		t.Fatalf("apply returned error: %v", err)
	}
	assertFileExists(t, filepath.Join(fixture.storePath(), "SKILL.md"))
	assertPathMissing(t, filepath.Join(fixture.pi, "demo"))
	assertPathMissing(t, filepath.Join(fixture.claude, "demo"))
}

func TestAgentSpecificRequiresConfiguredDir(t *testing.T) {
	fixture := newModeFixture(t)
	writeFile(t, filepath.Join(".", "config.yaml"), "install_mode: agent-specific\nskills:\n  - repo: "+fixture.repo+"\n    provider:\n      type: local\n    skills:\n      - name: demo\n")

	_, err := runCLI(t, "install", "-y")
	if err == nil {
		t.Fatal("agent-specific without dirs returned nil error")
	}
	for _, want := range []string{"agent-specific", "dirs"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
