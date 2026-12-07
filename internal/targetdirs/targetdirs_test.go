package targetdirs

import (
	"reflect"
	"strings"
	"testing"

	"github.com/ansidev/skill-manager-cli/internal/config"
)

func TestResolveExplicitDirsTakePrecedence(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{"pi": "/configured/pi"}}
	got, err := Resolve(" /a , /b ,/a ", "pi", cfg)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	want := []string{"/a", "/b"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Resolve() = %v, want %v", got, want)
	}
}

func TestResolveRejectsEmptyExplicitEntry(t *testing.T) {
	if _, err := Resolve("/a,,/b", "", &config.Config{}); err == nil {
		t.Fatal("Resolve() with empty entry returned nil error")
	}
}

func TestResolveSelectedAgents(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{
		"pi":    "/skills/pi",
		"codex": "/skills/codex",
	}}
	got, err := Resolve("", "codex, pi", cfg)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	want := []string{"/skills/codex", "/skills/pi"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Resolve() = %v, want %v", got, want)
	}
}

func TestResolveUnknownAgentFails(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{"pi": "/skills/pi"}}
	if _, err := Resolve("", "nope", cfg); err == nil {
		t.Fatal("Resolve() with unknown agent returned nil error")
	}
}

func TestResolveAllConfiguredDirsWhenNoSelection(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{
		"zeta":  "/skills/zeta",
		"alpha": "/skills/alpha",
		"blank": "  ",
	}}
	got, err := Resolve("", "", cfg)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	want := []string{"/skills/alpha", "/skills/zeta"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Resolve() = %v, want sorted configured dirs %v", got, want)
	}
}

func TestResolveHandlesNilConfig(t *testing.T) {
	got, err := Resolve("", "", nil)
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("Resolve() = %v, want empty", got)
	}
}

func TestResolveModeDefaultsToAgentSpecific(t *testing.T) {
	mode, source, err := ResolveMode("", &config.Config{})
	if err != nil {
		t.Fatalf("ResolveMode() error = %v", err)
	}
	if mode != ModeAgentSpecific {
		t.Errorf("mode = %q, want %q", mode, ModeAgentSpecific)
	}
	if source != ModeSourceDefault {
		t.Errorf("source = %q, want %q", source, ModeSourceDefault)
	}
}

func TestResolveModeUsesConfigWhenNoFlag(t *testing.T) {
	mode, source, err := ResolveMode("", &config.Config{InstallMode: config.InstallModeUniversalOnly})
	if err != nil {
		t.Fatalf("ResolveMode() error = %v", err)
	}
	if mode != ModeUniversalOnly {
		t.Errorf("mode = %q, want %q", mode, ModeUniversalOnly)
	}
	if source != ModeSourceConfig {
		t.Errorf("source = %q, want %q", source, ModeSourceConfig)
	}
}

func TestResolveModeFlagOverridesConfig(t *testing.T) {
	mode, source, err := ResolveMode(config.InstallModeUniversalOnly, &config.Config{InstallMode: config.InstallModeAgentSpecific})
	if err != nil {
		t.Fatalf("ResolveMode() error = %v", err)
	}
	if mode != ModeUniversalOnly {
		t.Errorf("mode = %q, want %q", mode, ModeUniversalOnly)
	}
	if source != ModeSourceFlag {
		t.Errorf("source = %q, want %q", source, ModeSourceFlag)
	}
}

func TestResolveModeRejectsUnknownFlagValue(t *testing.T) {
	_, _, err := ResolveMode("all", &config.Config{})
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"all", string(ModeUniversalOnly), string(ModeAgentSpecific)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestResolveForUniversalOnlyHasNoDirs(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{"pi": "/skills/pi"}}
	plan, err := ResolveFor("", "", nil, cfg, config.InstallModeUniversalOnly)
	if err != nil {
		t.Fatalf("ResolveFor() error = %v", err)
	}
	if len(plan.Dirs) != 0 {
		t.Errorf("dirs = %v, want none", plan.Dirs)
	}
}

func TestResolveForSubtractsExcludedDirs(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{
		"pi":     "/skills/pi",
		"claude": "/skills/claude",
	}}
	plan, err := ResolveFor("", "", []string{"pi"}, cfg, "")
	if err != nil {
		t.Fatalf("ResolveFor() error = %v", err)
	}
	if want := []string{"/skills/claude"}; !reflect.DeepEqual(plan.Dirs, want) {
		t.Errorf("dirs = %v, want %v", plan.Dirs, want)
	}
	if want := []string{"/skills/pi"}; !reflect.DeepEqual(plan.Excluded, want) {
		t.Errorf("excluded = %v, want %v", plan.Excluded, want)
	}
}

func TestResolveForExplicitDirsStillHonorExclusions(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{"pi": "/skills/pi"}}
	plan, err := ResolveFor("/skills/pi,/other", "", []string{"pi"}, cfg, "")
	if err != nil {
		t.Fatalf("ResolveFor() error = %v", err)
	}
	if want := []string{"/other"}; !reflect.DeepEqual(plan.Dirs, want) {
		t.Errorf("dirs = %v, want %v", plan.Dirs, want)
	}
}

func TestResolveForExcludesEveryDir(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{"pi": "/skills/pi"}}
	_, err := ResolveFor("", "", []string{"pi"}, cfg, "")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "excludes every") {
		t.Errorf("error %q does not explain the empty target set", err)
	}
}

func TestResolveForAgentSpecificWithoutDirs(t *testing.T) {
	_, err := ResolveFor("", "", nil, &config.Config{}, "")
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{string(ModeAgentSpecific), "dirs"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestResolveForUniversalOnlyIgnoresExclusions(t *testing.T) {
	cfg := &config.Config{Dirs: map[string]string{"pi": "/skills/pi"}}
	plan, err := ResolveFor("", "", []string{"pi"}, cfg, config.InstallModeUniversalOnly)
	if err != nil {
		t.Fatalf("ResolveFor() error = %v", err)
	}
	if len(plan.Dirs) != 0 || len(plan.Excluded) != 0 {
		t.Errorf("plan = %+v, want no dirs and no exclusions", plan)
	}
}
