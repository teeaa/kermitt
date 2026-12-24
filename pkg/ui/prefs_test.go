package ui

import (
	"path/filepath"
	"testing"

	"github.com/teeaa/kermitt/pkg/settings"
)

func testPrefs(t testing.TB) *prefs {
	t.Helper()
	return newPrefs(settings.NewStoreAt(filepath.Join(t.TempDir(), "settings.json")))
}

func TestPreferencesFallBackWhenDamagedOrOutOfRange(t *testing.T) {
	p := testPrefs(t)
	p.set("n", "99")
	if got := p.number("n", 0, 40, 7); got != 7 {
		t.Errorf("out of range number = %v", got)
	}
	p.set("c", "purple")
	if got := p.choice("c", "dark", "light"); got != "dark" {
		t.Errorf("unknown choice = %q", got)
	}
	p.set("j", "{oops")
	if got := loadJSON(p, "j", 3); got != 3 {
		t.Errorf("damaged JSON = %v", got)
	}
}

func TestWatchHearsRealChangesOnly(t *testing.T) {
	p := testPrefs(t)
	var heard []string
	cancel := p.watch(func(key string) { heard = append(heard, key) })
	p.set("a", "1")
	p.set("a", "1")
	cancel()
	p.set("a", "2")
	if len(heard) != 1 || heard[0] != "a" {
		t.Errorf("heard %v", heard)
	}
}
