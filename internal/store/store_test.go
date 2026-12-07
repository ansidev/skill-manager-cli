package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreSkillCopiesMissingSource(t *testing.T) {
	source := writeSkill(t, t.TempDir(), "source", map[string]string{
		"SKILL.md": "# Example\n",
		"bin/run":  "#!/bin/sh\necho run\n",
	})
	destination := filepath.Join(t.TempDir(), "store", "example")

	changed, err := StoreSkill(source, destination, false)
	if err != nil {
		t.Fatalf("StoreSkill() error = %v", err)
	}
	if !changed {
		t.Fatal("StoreSkill() changed = false, want true")
	}
	assertSkillContents(t, destination, map[string]string{
		"SKILL.md": "# Example\n",
		"bin/run":  "#!/bin/sh\necho run\n",
	})
}

func TestStoreSkillSkipsIdenticalDestination(t *testing.T) {
	root := t.TempDir()
	source := writeSkill(t, root, "source", map[string]string{"SKILL.md": "# Example\n"})
	destination := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})

	changed, err := StoreSkill(source, destination, false)
	if err != nil {
		t.Fatalf("StoreSkill() error = %v", err)
	}
	if changed {
		t.Fatal("StoreSkill() changed = true, want false for identical directories")
	}
}

func TestStoreSkillReplacesDestinationSymlinkWithPhysicalCopy(t *testing.T) {
	root := t.TempDir()
	source := writeSkill(t, root, "source", map[string]string{"SKILL.md": "# Example\n"})
	external := writeSkill(t, root, "external/example", map[string]string{"SKILL.md": "# Example\n"})
	destination := filepath.Join(root, "store", "example")
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, destination); err != nil {
		t.Fatal(err)
	}

	changed, err := StoreSkill(source, destination, false)
	if err != nil {
		t.Fatalf("StoreSkill() error = %v", err)
	}
	if !changed {
		t.Fatal("StoreSkill() changed = false, want replacement of destination symlink")
	}
	info, err := os.Lstat(destination)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("destination remains a symlink, want physical store copy")
	}
}

func TestStoreSkillTreatsDifferentSymlinkTargetsAsChanged(t *testing.T) {
	root := t.TempDir()
	shared := filepath.Join(root, "shared")
	if err := os.WriteFile(shared, []byte("same contents"), 0o644); err != nil {
		t.Fatal(err)
	}
	source := writeSkill(t, root, "source", map[string]string{"SKILL.md": "# Example\n"})
	if err := os.Symlink("../shared", filepath.Join(source, "payload")); err != nil {
		t.Fatal(err)
	}
	destination := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	if err := os.Symlink("../../shared", filepath.Join(destination, "payload")); err != nil {
		t.Fatal(err)
	}

	changed, err := StoreSkill(source, destination, false)
	if err != nil {
		t.Fatalf("StoreSkill() error = %v", err)
	}
	if !changed {
		t.Fatal("StoreSkill() changed = false, want replacement for different symlink targets")
	}
	assertLinkTarget(t, filepath.Join(destination, "payload"), "../shared")
}

func TestStoreSkillOverwriteSynchronizesDestinationAndRemovesStaleEntries(t *testing.T) {
	root := t.TempDir()
	source := writeSkill(t, root, "source", map[string]string{
		"SKILL.md": "# Upstream\n",
		"new.txt":  "new\n",
	})
	destination := writeSkill(t, root, "store/example", map[string]string{
		"SKILL.md":  "# Local changes\n",
		"stale.txt": "remove me\n",
	})

	changed, err := StoreSkill(source, destination, true)
	if err != nil {
		t.Fatalf("StoreSkill(overwrite) error = %v", err)
	}
	if !changed {
		t.Fatal("StoreSkill(overwrite) changed = false, want true")
	}
	assertSkillContents(t, destination, map[string]string{
		"SKILL.md": "# Upstream\n",
		"new.txt":  "new\n",
	})
	if _, err := os.Lstat(filepath.Join(destination, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale entry error = %v, want not exist", err)
	}
}

func TestStoreSkillReplacesChangedDestination(t *testing.T) {
	root := t.TempDir()
	source := writeSkill(t, root, "source", map[string]string{
		"SKILL.md": "# New\n",
		"bin/run":  "new\n",
	})
	destination := writeSkill(t, root, "store/example", map[string]string{
		"SKILL.md":  "# Old\n",
		"stale.txt": "remove me\n",
	})

	changed, err := StoreSkill(source, destination, false)
	if err != nil {
		t.Fatalf("StoreSkill() error = %v", err)
	}
	if !changed {
		t.Fatal("StoreSkill() changed = false, want true")
	}
	assertSkillContents(t, destination, map[string]string{
		"SKILL.md": "# New\n",
		"bin/run":  "new\n",
	})
	if _, err := os.Lstat(filepath.Join(destination, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("stale file error = %v, want not exist", err)
	}
}

func writeSkill(t *testing.T, root, name string, files map[string]string) string {
	t.Helper()
	path := filepath.Join(root, name)
	for relativePath, contents := range files {
		filePath := filepath.Join(path, relativePath)
		if err := os.MkdirAll(filepath.Dir(filePath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q): %v", filePath, err)
		}
		if err := os.WriteFile(filePath, []byte(contents), 0o644); err != nil {
			t.Fatalf("WriteFile(%q): %v", filePath, err)
		}
	}
	return path
}

func assertSkillContents(t *testing.T, path string, want map[string]string) {
	t.Helper()
	for relativePath, wantContents := range want {
		got, err := os.ReadFile(filepath.Join(path, relativePath))
		if err != nil {
			t.Fatalf("ReadFile(%q): %v", relativePath, err)
		}
		if string(got) != wantContents {
			t.Errorf("contents of %q = %q, want %q", relativePath, got, wantContents)
		}
	}
}

func TestLinkSkillCreatesAndPreservesManagedLink(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	linkPath := filepath.Join(root, "agent", "skills", "example")
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatal(err)
	}

	changed, err := LinkSkill(storePath, linkPath, false)
	if err != nil {
		t.Fatalf("LinkSkill() error = %v", err)
	}
	if !changed {
		t.Fatal("LinkSkill() changed = false, want true")
	}
	assertLinkTarget(t, linkPath, storePath)

	changed, err = LinkSkill(storePath, linkPath, false)
	if err != nil {
		t.Fatalf("LinkSkill() on managed link error = %v", err)
	}
	if changed {
		t.Fatal("LinkSkill() changed = true, want false for matching link")
	}
}

func TestLinkSkillReplacesDifferentSymlink(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	otherPath := writeSkill(t, root, "other/example", map[string]string{"SKILL.md": "# Other\n"})
	linkPath := filepath.Join(root, "agent", "skills", "example")
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherPath, linkPath); err != nil {
		t.Fatal(err)
	}

	changed, err := LinkSkill(storePath, linkPath, false)
	if err != nil {
		t.Fatalf("LinkSkill() error = %v", err)
	}
	if !changed {
		t.Fatal("LinkSkill() changed = false, want true")
	}
	assertLinkTarget(t, linkPath, storePath)
}

func TestLinkSkillOverwriteReplacesExistingTarget(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	linkPath := filepath.Join(root, "agent", "skills", "example")
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(linkPath, []byte("user-owned"), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := LinkSkill(storePath, linkPath, true)
	if err != nil {
		t.Fatalf("LinkSkill(overwrite) error = %v", err)
	}
	if !changed {
		t.Fatal("LinkSkill(overwrite) changed = false, want true")
	}
	assertLinkTarget(t, linkPath, storePath)
}

func TestLinkSkillRejectsNonSymlinkDestination(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	linkPath := filepath.Join(root, "agent", "skills", "example")
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(linkPath, []byte("user-owned"), 0o644); err != nil {
		t.Fatal(err)
	}

	changed, err := LinkSkill(storePath, linkPath, false)
	if changed {
		t.Fatal("LinkSkill() changed = true, want false for conflict")
	}
	if !errors.Is(err, ErrPathConflict) {
		t.Fatalf("LinkSkill() error = %v, want ErrPathConflict", err)
	}
	contents, err := os.ReadFile(linkPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "user-owned" {
		t.Errorf("conflicting file contents = %q, want preserved contents", contents)
	}
}

func assertLinkTarget(t *testing.T, linkPath, wantTarget string) {
	t.Helper()
	gotTarget, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("Readlink(%q): %v", linkPath, err)
	}
	if gotTarget != wantTarget {
		t.Errorf("link target = %q, want %q", gotTarget, wantTarget)
	}
}

func TestUnlinkManagedSkillRemovesOnlyManagedSymlink(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	otherPath := writeSkill(t, root, "other/example", map[string]string{"SKILL.md": "# Other\n"})

	managedLink := filepath.Join(root, "agent", "managed")
	unownedLink := filepath.Join(root, "agent", "unowned")
	regularFile := filepath.Join(root, "agent", "regular")
	if err := os.MkdirAll(filepath.Dir(managedLink), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(storePath, managedLink); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherPath, unownedLink); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(regularFile, []byte("user-owned"), 0o644); err != nil {
		t.Fatal(err)
	}

	removed, err := UnlinkManagedSkill(storePath, managedLink)
	if err != nil || !removed {
		t.Fatalf("UnlinkManagedSkill(managed) = (%v, %v), want (true, nil)", removed, err)
	}
	if _, err := os.Lstat(managedLink); !os.IsNotExist(err) {
		t.Fatalf("managed link error = %v, want removed", err)
	}

	for _, path := range []string{unownedLink, regularFile} {
		removed, err := UnlinkManagedSkill(storePath, path)
		if removed || !errors.Is(err, ErrPathConflict) {
			t.Fatalf("UnlinkManagedSkill(%q) = (%v, %v), want path conflict", path, removed, err)
		}
	}
	if removed, err := UnlinkManagedSkill(storePath, filepath.Join(root, "agent", "missing")); err != nil || removed {
		t.Fatalf("UnlinkManagedSkill(missing) = (%v, %v), want (false, nil)", removed, err)
	}
	if _, err := os.Lstat(unownedLink); err != nil {
		t.Fatalf("unowned link should remain: %v", err)
	}
	if contents, err := os.ReadFile(regularFile); err != nil || string(contents) != "user-owned" {
		t.Fatalf("regular file should remain, got %q, %v", contents, err)
	}
}

func TestRemoveSkillRemovesStoreAndIgnoresMissingPath(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})

	if err := RemoveSkill(storePath); err != nil {
		t.Fatalf("RemoveSkill() error = %v", err)
	}
	if _, err := os.Lstat(storePath); !os.IsNotExist(err) {
		t.Fatalf("store path error = %v, want removed", err)
	}
	if err := RemoveSkill(storePath); err != nil {
		t.Fatalf("RemoveSkill() on missing path error = %v", err)
	}
}

func TestManagedLinkDetectsOnlyLinksToStore(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	link := filepath.Join(root, "target", "example")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(storePath, link); err != nil {
		t.Fatal(err)
	}
	managed, err := ManagedLink(storePath, link)
	if err != nil {
		t.Fatalf("ManagedLink() error = %v", err)
	}
	if !managed {
		t.Fatal("ManagedLink() = false, want true for a link into the store")
	}
}

func TestManagedLinkRejectsForeignAndMissingPaths(t *testing.T) {
	root := t.TempDir()
	storePath := writeSkill(t, root, "store/example", map[string]string{"SKILL.md": "# Example\n"})
	other := writeSkill(t, root, "other/example", map[string]string{"SKILL.md": "# Other\n"})
	link := filepath.Join(root, "target", "example")
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{
		"foreign symlink": link,
		"missing path":    filepath.Join(root, "target", "absent"),
		"regular file":    filepath.Join(root, "target", "file"),
	} {
		if name == "regular file" {
			if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		managed, err := ManagedLink(storePath, path)
		if err != nil {
			t.Fatalf("%s: ManagedLink() error = %v", name, err)
		}
		if managed {
			t.Errorf("%s: ManagedLink() = true, want false", name)
		}
	}
}
