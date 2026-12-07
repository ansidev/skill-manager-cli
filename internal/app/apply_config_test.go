package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyUsesConfigFromFlag(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "from-custom", "SKILL.md"), "# Custom\n")
	target := filepath.Join(root, "agent", "skills")
	customConfig := filepath.Join(root, "elsewhere", "custom.yaml")
	writeFile(t, customConfig, "dirs:\n  pi: "+target+"\nskills:\n  - repo: "+repository+"\n    provider:\n      type: local\n    skills:\n      - name: from-custom\n")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output

	if err := app.Run([]string{"skill", "apply", "--yes", "--dry-run", "--agents", "pi", "--config", customConfig}); err != nil {
		t.Fatalf("apply returned error: %v\n%s", err, output.String())
	}

	assertOutputContains(t, output.String(), "Skills to install", "from-custom")
	if _, err := os.Stat(filepath.Join(root, "config.yaml")); !os.IsNotExist(err) {
		t.Fatalf("working-directory config.yaml was created or read: %v", err)
	}
}

func TestApplyUsesConfigFromShortFlag(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "from-custom", "SKILL.md"), "# Custom\n")
	target := filepath.Join(root, "agent", "skills")
	customConfig := filepath.Join(root, "elsewhere", "custom.yaml")
	writeFile(t, customConfig, "dirs:\n  pi: "+target+"\nskills:\n  - repo: "+repository+"\n    provider:\n      type: local\n    skills:\n      - name: from-custom\n")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output

	if err := app.Run([]string{"skill", "apply", "--yes", "--dry-run", "--agents", "pi", "-c", customConfig}); err != nil {
		t.Fatalf("apply returned error: %v\n%s", err, output.String())
	}

	assertOutputContains(t, output.String(), "Skills to install", "from-custom")
}

func TestApplyWithoutFlagUsesWorkingDirectoryConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "from-default", "SKILL.md"), "# Default\n")
	target := filepath.Join(root, "agent", "skills")
	writeFile(t, filepath.Join(root, "config.yaml"), "dirs:\n  pi: "+target+"\nskills:\n  - repo: "+repository+"\n    provider:\n      type: local\n    skills:\n      - name: from-default\n")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output

	if err := app.Run([]string{"skill", "apply", "--yes", "--dry-run", "--agents", "pi"}); err != nil {
		t.Fatalf("apply returned error: %v\n%s", err, output.String())
	}

	assertOutputContains(t, output.String(), "Skills to install", "from-default")
}

func TestApplyReportsMissingConfigPath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)
	missing := filepath.Join(root, "elsewhere", "missing.yaml")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", missing})
	if err == nil {
		t.Fatalf("apply should fail for a missing config:\n%s", output.String())
	}
	if want := "load config " + missing + ":"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
	assertNoApplyPlan(t, output.String())
}

func TestApplyReportsUnreadableConfigPath(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)
	unreadable := filepath.Join(root, "elsewhere", "unreadable.yaml")
	writeFile(t, unreadable, "skills: []\n")
	if err := os.Chmod(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o644) })

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", unreadable})
	if err == nil {
		t.Fatalf("apply should fail for an unreadable config:\n%s", output.String())
	}
	if want := "load config " + unreadable + ":"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
	if !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("error = %q, want the underlying cause", err.Error())
	}
	assertNoApplyPlan(t, output.String())
}

func TestApplyReportsUnparsableConfigPath(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)
	broken := filepath.Join(root, "elsewhere", "broken.yaml")
	writeFile(t, broken, "skills: [unclosed\n")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", broken})
	if err == nil {
		t.Fatalf("apply should fail for an unparsable config:\n%s", output.String())
	}
	if want := "load config " + broken + ":"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
	assertNoApplyPlan(t, output.String())
}

func TestApplyReportsInvalidConfigPathValidation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)
	invalid := filepath.Join(root, "elsewhere", "invalid.yaml")
	writeFile(t, invalid, "skills:\n  - repo: example\n    provider:\n      type: bogus\n")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", invalid})
	if err == nil {
		t.Fatalf("apply should fail for an invalid config:\n%s", output.String())
	}
	if want := "load config " + invalid + ":"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to contain %q", err.Error(), want)
	}
	if !strings.Contains(err.Error(), "invalid provider.type") {
		t.Fatalf("error = %q, want the validation cause", err.Error())
	}
	assertNoApplyPlan(t, output.String())
}

func assertNoApplyPlan(t *testing.T, output string) {
	t.Helper()
	for _, heading := range []string{"Skills to install", "Skills to uninstall"} {
		if strings.Contains(output, heading) {
			t.Fatalf("output contains %q and should not print a plan:\n%s", heading, output)
		}
	}
}

func TestApplyFailsFastOnConflictFromCustomConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repoA := filepath.Join(root, "repo-a")
	writeFile(t, filepath.Join(repoA, "skills", "shared", "SKILL.md"), "# From A\n")
	target := filepath.Join(root, "agent", "skills")
	conflict := filepath.Join(root, "elsewhere", "conflict.yaml")
	writeFile(t, conflict, "dirs:\n  pi: "+target+"\nskills:\n  - repo: "+repoA+"\n    provider:\n      type: local\n    skills:\n      - name: shared\n  - repo: unreachable/repo\n    provider:\n      type: custom\n      base_url: http://127.0.0.1:9/git\n    skills:\n      - name: shared\n        state: uninstalled\n")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", conflict})
	if err == nil {
		t.Fatalf("apply should fail fast on a conflicting custom config:\n%s", output.String())
	}
	assertOutputContains(t, output.String(), "Skill conflicts", "conflicting states", "repo-a", "unreachable/repo")
	assertNoApplyPlan(t, output.String())
	if bytes.Contains(output.Bytes(), []byte("Clone repo")) {
		t.Fatalf("fail-fast must exit before acquiring any repository:\n%s", output.String())
	}
	assertPathMissing(t, filepath.Join(root, ".agents", "skills", "shared"))
	assertPathMissing(t, filepath.Join(target, "shared"))
}

func TestApplyDryRunWithCustomConfigChangesNoFiles(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "custom", "SKILL.md"), "# Custom\n")
	target := filepath.Join(root, "agent", "skills")
	installConfig := filepath.Join(root, "elsewhere", "install.yaml")
	writeFile(t, installConfig, customLocalConfig(target, repository, "custom"))
	uninstallConfig := filepath.Join(root, "elsewhere", "uninstall.yaml")
	writeFile(t, uninstallConfig, "dirs:\n  pi: "+target+"\nskills:\n  - repo: "+repository+"\n    provider:\n      type: local\n    skills:\n      - name: custom\n        state: uninstalled\n")
	storePath := filepath.Join(root, ".agents", "skills", "custom")
	linkPath := filepath.Join(target, "custom")

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output

	// A dry run of an install must not create anything.
	if err := app.Run([]string{"skill", "apply", "--yes", "--dry-run", "--agents", "pi", "--config", installConfig}); err != nil {
		t.Fatalf("dry run returned error: %v\n%s", err, output.String())
	}
	assertOutputContains(t, output.String(), "Skills to install", "custom")
	assertPathMissing(t, storePath)
	assertPathMissing(t, linkPath)

	// Install for real, then dry run an uninstall: nothing may be removed.
	if err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", installConfig}); err != nil {
		t.Fatalf("apply returned error: %v\n%s", err, output.String())
	}
	assertLinkTarget(t, linkPath, storePath)

	output.Reset()
	if err := app.Run([]string{"skill", "apply", "--yes", "--dry-run", "--agents", "pi", "--config", uninstallConfig}); err != nil {
		t.Fatalf("dry run returned error: %v\n%s", err, output.String())
	}
	assertOutputContains(t, output.String(), "Skills to uninstall", "custom")
	assertLinkTarget(t, linkPath, storePath)
	if _, err := os.Stat(filepath.Join(storePath, "SKILL.md")); err != nil {
		t.Fatalf("dry run removed the stored skill: %v", err)
	}
}

func TestApplyCustomConfigHonorsOverwrite(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "example", "SKILL.md"), "# Upstream\n")
	target := filepath.Join(root, "agent", "skills")
	storePath := filepath.Join(root, ".agents", "skills", "example")
	writeFile(t, filepath.Join(target, "example", "user.txt"), "replace me\n")
	writeFile(t, filepath.Join(storePath, "SKILL.md"), "# Local\n")
	writeFile(t, filepath.Join(storePath, "stale.txt"), "remove me\n")
	customConfig := filepath.Join(root, "elsewhere", "custom.yaml")
	writeFile(t, customConfig, customLocalConfig(target, repository, "example"))

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	if err := app.Run([]string{"skill", "apply", "--yes", "--overwrite", "--agents", "pi", "--config", customConfig}); err != nil {
		t.Fatalf("apply --overwrite with a custom config returned error: %v\n%s", err, output.String())
	}
	assertLinkTarget(t, filepath.Join(target, "example"), storePath)
	contents, err := os.ReadFile(filepath.Join(storePath, "SKILL.md"))
	if err != nil || string(contents) != "# Upstream\n" {
		t.Fatalf("stored skill contents = %q, %v; want upstream contents", contents, err)
	}
	if _, err := os.Lstat(filepath.Join(storePath, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale store entry error = %v, want not exist", err)
	}
}

func TestApplyCustomConfigHonorsSkillDirs(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "custom", "SKILL.md"), "# Custom\n")
	configuredTarget := filepath.Join(root, "agent", "skills")
	selectedTarget := filepath.Join(root, "selected", "skills")
	customConfig := filepath.Join(root, "elsewhere", "custom.yaml")
	writeFile(t, customConfig, customLocalConfig(configuredTarget, repository, "custom"))

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	if err := app.Run([]string{"skill", "apply", "--yes", "--skill-dirs", selectedTarget, "--config", customConfig}); err != nil {
		t.Fatalf("apply --skill-dirs with a custom config returned error: %v\n%s", err, output.String())
	}
	assertLinkTarget(t, filepath.Join(selectedTarget, "custom"), filepath.Join(root, ".agents", "skills", "custom"))
	assertPathMissing(t, filepath.Join(configuredTarget, "custom"))
}

func TestApplyCustomConfigIsNotModified(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "custom", "SKILL.md"), "# Custom\n")
	target := filepath.Join(root, "agent", "skills")
	customConfig := filepath.Join(root, "elsewhere", "custom.yaml")
	writeFile(t, customConfig, customLocalConfig(target, repository, "custom"))
	before, err := os.ReadFile(customConfig)
	if err != nil {
		t.Fatal(err)
	}

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	if err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", customConfig}); err != nil {
		t.Fatalf("apply returned error: %v\n%s", err, output.String())
	}

	after, err := os.ReadFile(customConfig)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("apply modified the custom config:\nbefore: %q\nafter:  %q", before, after)
	}
	assertPathMissing(t, filepath.Join(root, "config.yaml"))
}

func TestApplyRejectsBlankCustomConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	app := New("dev", "test")
	for _, blank := range []string{"", "   "} {
		var output bytes.Buffer
		app.Writer = &output
		err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", blank})
		if err == nil {
			t.Fatalf("apply should reject --config %q:\n%s", blank, output.String())
		}
		assertOutputContains(t, err.Error(), "--config", "config path is empty")
		assertNoApplyPlan(t, output.String())
	}
}

func TestApplyExpandsTildeInCustomConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "custom", "SKILL.md"), "# Custom\n")
	target := filepath.Join(root, "agent", "skills")
	writeFile(t, filepath.Join(root, "alt.yaml"), customLocalConfig(target, repository, "custom"))

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	if err := app.Run([]string{"skill", "apply", "--yes", "--agents", "pi", "--config", "~/alt.yaml"}); err != nil {
		t.Fatalf("apply with a ~/ config returned error: %v\n%s", err, output.String())
	}
	assertOutputContains(t, output.String(), "Skills to install", "custom")
	assertLinkTarget(t, filepath.Join(target, "custom"), filepath.Join(root, ".agents", "skills", "custom"))
}

func TestApplyConfigFlagIsRejectedByOtherCommands(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, command := range []string{"install", "uninstall"} {
		t.Run(command, func(t *testing.T) {
			app := New("dev", "test")
			var output bytes.Buffer
			app.Writer = &output
			err := app.Run([]string{"skill", command, "--config", "x"})
			if err == nil {
				t.Fatalf("%s should reject --config:\n%s", command, output.String())
			}
			assertOutputContains(t, err.Error(), "flag provided but not defined")
		})
	}
}

func TestOtherCommandsUseWorkingDirectoryConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	repository := filepath.Join(root, "repository")
	writeFile(t, filepath.Join(repository, "skills", "custom", "SKILL.md"), "# Custom\n")
	target := filepath.Join(root, "agent", "skills")
	writeFile(t, filepath.Join(root, "config.yaml"), customLocalConfig(target, repository, "custom"))

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	if err := app.Run([]string{"skill", "install", "-y"}); err != nil {
		t.Fatalf("install using ./config.yaml returned error: %v\n%s", err, output.String())
	}
	assertLinkTarget(t, filepath.Join(target, "custom"), filepath.Join(root, ".agents", "skills", "custom"))

	if err := app.Run([]string{"skill", "uninstall", "--skill", "custom", "-y"}); err != nil {
		t.Fatalf("uninstall using ./config.yaml returned error: %v\n%s", err, output.String())
	}
	assertPathMissing(t, filepath.Join(target, "custom"))
	assertPathMissing(t, filepath.Join(root, ".agents", "skills", "custom"))
}

func TestInitWritesWorkingDirectoryConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	changeDirectory(t, root)

	app := New("dev", "test")
	var output bytes.Buffer
	app.Writer = &output
	if err := app.Run([]string{"skill", "init"}); err != nil {
		t.Fatalf("init returned error: %v\n%s", err, output.String())
	}
	if _, err := os.Stat(filepath.Join(root, "config.yaml")); err != nil {
		t.Fatalf("init did not create ./config.yaml: %v", err)
	}
}

// customLocalConfig renders a config with one local repository and a chosen
// target directory, so tests can keep the config outside the working directory.
func customLocalConfig(target, repository string, names ...string) string {
	var builder strings.Builder
	builder.WriteString("dirs:\n  pi: " + target + "\nskills:\n  - repo: " + repository + "\n    provider:\n      type: local\n    skills:\n")
	for _, name := range names {
		builder.WriteString("      - name: " + name + "\n")
	}
	return builder.String()
}
