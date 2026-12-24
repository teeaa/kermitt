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

func TestLoginShellEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	shell := filepath.Join(t.TempDir(), "shell")
	script := `#!/bin/sh
echo 'welcome from the profile'
export PATH=/home/me/google-cloud-sdk/bin:/usr/bin:/bin KUBECONFIG=/home/me/a:/home/me/b=c AWS_PROFILE=shell AWS_REGION=eu-west-1 OTHER=x
exec sh -c "$2"
`
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	// Setenv restores the variables after the test, also the ones it unsets here
	for _, name := range []string{"KUBECONFIG", "AWS_REGION", "OTHER"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv("AWS_PROFILE", "own")

	env := loginShellEnv(shell)
	if got, want := env["PATH"], "/home/me/google-cloud-sdk/bin:/usr/bin:/bin"; got != want {
		t.Errorf("PATH: got %q, want %q", got, want)
	}
	addClusterEnv(env)
	for name, want := range map[string]string{
		"KUBECONFIG":  "/home/me/a:/home/me/b=c",
		"AWS_REGION":  "eu-west-1",
		"AWS_PROFILE": "own", // what the app was started with wins
		"OTHER":       "",
	} {
		if got := os.Getenv(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}

	if env := loginShellEnv("/no/such/shell"); len(env) != 0 {
		t.Errorf("expected nothing from a missing shell, got %v", env)
	}
}
