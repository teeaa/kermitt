package settings

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/teeaa/wails-shared/files"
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
	store1.SetPreference("kermitt_theme_preset", "tokyo-night")
	store1.SetPreference("kermitt:sidebar-open", "false")
	if got := store1.Preference("kermitt:sidebar-open"); got != "false" {
		t.Fatalf("expected a preference to hold at once, got %q", got)
	}
	if err := store1.Flush(); err != nil {
		t.Fatalf("Flush failed: %v", err)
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

func TestSetLastContext_LeavesTheNamespaceOfThePreviousOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	store := NewStoreAt(path)
	if err := store.SetLastNamespace("staging", "payments"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetLastContext("prod"); err != nil {
		t.Fatal(err)
	}
	restarted := NewStoreAt(path)
	if ns := restarted.GetNamespaceForContext("prod"); ns != "" {
		t.Errorf("prod opens in %q, which was chosen in staging", ns)
	}
	if ns := restarted.GetNamespaceForContext("staging"); ns != "payments" {
		t.Errorf("staging opens in %q, want payments", ns)
	}
}

func TestDamagedSettingsAreBackedUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	damaged := `{"lastContext": "prod", "preferences": {`
	if err := os.WriteFile(path, []byte(damaged), 0o644); err != nil {
		t.Fatal(err)
	}

	store := NewStoreAt(path)
	if damage, ok := errors.AsType[*files.DamagedError](store.LoadError()); !ok || damage.MovedTo != path+".damaged" {
		t.Errorf("it does not say where the file went: %v", store.LoadError())
	}
	if err := store.SetLastNamespace("dev", "default"); err != nil {
		t.Fatal(err)
	}

	if got, _ := os.ReadFile(path + ".damaged"); string(got) != damaged {
		t.Fatalf("backup holds %q, want %q", got, damaged)
	}
	if ns := NewStoreAt(path).GetNamespaceForContext("dev"); ns != "default" {
		t.Fatalf("expected new settings to be saved, got namespace %q", ns)
	}
}

func TestFailedSaveKeepsChangeForTheNextOne(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kermitt")
	path := filepath.Join(dir, "settings.json")
	store := NewStoreAt(path)
	if err := store.SetLastNamespace("prod", "payments"); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // so that the folder can't be made again
		t.Fatal(err)
	}
	if ns, err := store.SetLastContext("prod"); err == nil || ns != "payments" {
		t.Fatalf("expected the saved namespace and an error, got %q, %v", ns, err)
	}
	store.SetPreference("k", "v")
	if err := store.Flush(); err == nil {
		t.Fatal("expected Flush to report that the preference is not saved")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := NewStoreAt(path).Get(); got.LastContext != "prod" || got.Preferences["k"] != "v" {
		t.Errorf("saved %+v", got)
	}
}

func TestSettingsThatCannotBeReadAreNotReplaced(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	saved := `{"lastContext": "prod"}`
	if err := os.WriteFile(path, []byte(saved), 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("this system or user can read any file")
	}
	store := NewStoreAt(path)
	if store.LoadError() == nil {
		t.Error("it does not say that it could not read the file")
	}
	if err := store.SetLastNamespace("dev", "default"); err == nil {
		t.Error("expected an error, as nothing was saved")
	}
	if ns := store.GetNamespaceForContext("dev"); ns != "default" {
		t.Errorf("the change does not hold until the app quits: %q", ns)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != saved {
		t.Errorf("the file now holds %q", got)
	}
}
