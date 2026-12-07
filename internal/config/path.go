package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolvePath resolves a user-supplied config path to an absolute path. It
// trims surrounding whitespace, expands a leading "~" or "~/" against the
// user's home directory, and makes the result absolute against the current
// working directory. Other "~"-prefixed values and environment variables are
// left literal, and no file is read.
func ResolvePath(raw string) (string, error) {
	path := strings.TrimSpace(raw)
	if path == "" {
		return "", errors.New("config path is empty")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory for %q: %w", raw, err)
		}
		if path == "~" {
			path = home
		} else {
			path = filepath.Join(home, path[2:])
		}
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve %q: %w", raw, err)
	}
	return absolute, nil
}
