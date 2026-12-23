package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// isolateConfigDir redirects os.UserConfigDir on every platform to a temporary directory so tests
// never touch the developer's saved window state.
func isolateConfigDir(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)

	resolved, err := os.UserConfigDir()
	if err != nil {
		t.Fatalf("failed to resolve config dir: %v", err)
	}
	if !strings.HasPrefix(resolved, dir) {
		t.Fatalf("config dir %q is not isolated under %q", resolved, dir)
	}
}

func TestWindowSizePersistence(t *testing.T) {
	isolateConfigDir(t)

	// Test default fallback
	w, h := loadWindowSize(1350, 850)
	if w != 1350 || h != 850 {
		t.Errorf("expected default window size 1350x850 with no saved state, got %dx%d", w, h)
	}

	// Test saving valid size
	saveWindowSize(1400, 900)
	wSaved, hSaved := loadWindowSize(1350, 850)
	if wSaved != 1400 || hSaved != 900 {
		t.Errorf("expected loaded size 1400x900, got %dx%d", wSaved, hSaved)
	}

	// Test saving too-small size (should be ignored)
	saveWindowSize(400, 300)
	wIgnored, hIgnored := loadWindowSize(1350, 850)
	if wIgnored != 1400 || hIgnored != 900 {
		t.Errorf("expected size to remain 1400x900, got %dx%d", wIgnored, hIgnored)
	}
}

func TestGetWindowConfigPath(t *testing.T) {
	isolateConfigDir(t)

	path := getWindowConfigPath()
	if path == "" {
		t.Fatal("expected non-empty config path")
	}
	if filepath.Base(path) != "window.json" && filepath.Base(path) != "window-state.json" {
		t.Errorf("unexpected filename: %s", filepath.Base(path))
	}
}

func TestLoginShellPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	shell := filepath.Join(t.TempDir(), "shell")
	script := "#!/bin/sh\necho 'welcome from the profile'\nPATH=/home/me/google-cloud-sdk/bin:/usr/bin:/bin\nexport PATH\nexec sh -c \"$2\"\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := loginShellPath(shell), "/home/me/google-cloud-sdk/bin:/usr/bin:/bin"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := loginShellPath("/no/such/shell"); got != "" {
		t.Fatalf("expected no PATH from a missing shell, got %q", got)
	}
}
