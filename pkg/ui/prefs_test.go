package ui

import (
	"path/filepath"
	"testing"

	"github.com/teeaa/kermitt/pkg/settings"
)

func testPrefs(t testing.TB) *prefs {
	t.Helper()
	store := settings.NewStoreAt(filepath.Join(t.TempDir(), "settings.json"))
	t.Cleanup(func() { _ = store.Flush() }) // no write may be under way when the folder is removed
	return newPrefs(store)
}

func TestPreferencesThatAreNullCanBeChanged(t *testing.T) {
	p := testPrefs(t)
	p.set(historyKey, "null")
	p.set(environmentsKey, " null\n")
	p.remember("search", "api")
	p.setEnvironment("ctx", envDev)
	if got := p.history("search"); len(got) != 1 || got[0] != "api" {
		t.Errorf("history %v", got)
	}
	if got := p.chosenEnvironment("ctx"); got != envDev {
		t.Errorf("environment %q", got)
	}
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

func TestPreferencesAreDecodedOncePerChange(t *testing.T) {
	p := testPrefs(t)
	decoded := 0
	read := func() int {
		return cached(p, "n", func() int { decoded++; return loadJSON(p, "n", 1) })
	}
	for _, step := range []struct {
		set           string
		want, decoded int
	}{{"", 1, 1}, {"2", 2, 2}, {"3", 3, 3}} {
		p.set("n", step.set)
		if a, b := read(), read(); a != step.want || b != step.want || decoded != step.decoded {
			t.Errorf("after %q: read %d and %d, decoded %d times", step.set, a, b, decoded)
		}
	}
}
