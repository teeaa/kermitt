package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func TestStorePersistenceAcrossRestarts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")

	store1 := NewStoreAt(path)
	if _, err := store1.SetLastContext("staging-eks"); err != nil {
		t.Fatalf("SetLastContext failed: %v", err)
	}
	if err := store1.SetLastNamespace("staging-eks", "payments"); err != nil {
		t.Fatalf("SetLastNamespace failed: %v", err)
	}
	if err := store1.PatchPreferences(map[string]string{
		"kermitt_theme_preset": "tokyo-night",
		"kermitt:sidebar-open": "false",
	}); err != nil {
		t.Fatalf("PatchPreferences failed: %v", err)
	}

	// Simulate app restart with a fresh Store reading the same file
	store2 := NewStoreAt(path)
	got := store2.Get()
	if got.LastContext != "staging-eks" {
		t.Fatalf("expected lastContext staging-eks, got %q", got.LastContext)
	}
	if got.LastNamespace != "payments" {
		t.Fatalf("expected lastNamespace payments, got %q", got.LastNamespace)
	}
	if ns := store2.GetNamespaceForContext("staging-eks"); ns != "payments" {
		t.Fatalf("expected saved namespace payments for staging-eks, got %q", ns)
	}
	if got.Preferences["kermitt_theme_preset"] != "tokyo-night" {
		t.Fatalf("expected theme preset tokyo-night, got %q", got.Preferences["kermitt_theme_preset"])
	}
	if got.Preferences["kermitt:sidebar-open"] != "false" {
		t.Fatalf("expected sidebar-open false, got %q", got.Preferences["kermitt:sidebar-open"])
	}

	// Switch context and back to confirm per-context namespace recall
	if _, err := store2.SetLastContext("dev-cluster"); err != nil {
		t.Fatalf("SetLastContext(dev-cluster) failed: %v", err)
	}
	if err := store2.SetLastNamespace("dev-cluster", "all"); err != nil {
		t.Fatalf("SetLastNamespace(dev-cluster) failed: %v", err)
	}

	restoredNs, err := store2.SetLastContext("staging-eks")
	if err != nil {
		t.Fatalf("SetLastContext(staging-eks) failed: %v", err)
	}
	if restoredNs != "payments" {
		t.Fatalf("expected restored namespace payments, got %q", restoredNs)
	}
}

func TestDamagedSettingsAreBackedUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	damaged := `{"lastContext": "prod", "preferences": {`
	if err := os.WriteFile(path, []byte(damaged), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := NewStoreAt(path).SetLastNamespace("dev", "default"); err != nil {
		t.Fatal(err)
	}

	backups, _ := filepath.Glob(path + ".damaged-*")
	if len(backups) != 1 {
		t.Fatalf("expected one backup, got %v", backups)
	}
	if got, _ := os.ReadFile(backups[0]); string(got) != damaged {
		t.Fatalf("backup holds %q, want %q", got, damaged)
	}
	if ns := NewStoreAt(path).GetNamespaceForContext("dev"); ns != "default" {
		t.Fatalf("expected new settings to be saved, got namespace %q", ns)
	}
}
