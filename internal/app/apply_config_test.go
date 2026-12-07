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
