package ui

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/teeaa/kermitt/pkg/settings"
)

// prefs are the user's preferences in settings.json. All windows share them.
type prefs struct {
	store     *settings.Store
	mu        sync.Mutex
	listeners map[int]func(key string)
	nextID    int
	decoded   map[string]decodedPref
}

// decodedPref is what a preference was decoded to when it was raw.
type decodedPref struct {
	raw   string
	value any
}

func newPrefs(store *settings.Store) *prefs {
	return &prefs{store: store, listeners: map[int]func(string){}, decoded: map[string]decodedPref{}}
}

func (p *prefs) get(key string) string { return p.store.Preference(key) }

func (p *prefs) set(key, value string) {
	if p.get(key) == value {
		return
	}
	p.store.SetPreference(key, value)
	p.mu.Lock()
	listeners := make([]func(string), 0, len(p.listeners))
	for _, l := range p.listeners {
		listeners = append(listeners, l)
	}
	p.mu.Unlock()
	for _, l := range listeners {
		l(key)
	}
}

// watch calls fn with the key of every preference that changes, on the goroutine that changes it.
func (p *prefs) watch(fn func(key string)) (cancel func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id := p.nextID
	p.nextID++
	p.listeners[id] = fn
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.listeners, id)
	}
}

func (p *prefs) setJSON(key string, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		slog.Warn("[SETTINGS] Could not encode a preference", "key", key, "error", err)
		return
	}
	p.set(key, string(data))
}

// loadJSON reads a preference over fallback, so that fields missing from it keep their default.
func loadJSON[T any](p *prefs, key string, fallback T) T {
	raw := strings.TrimSpace(p.get(key))
	if raw == "" || raw == "null" { // null would make a map nil, which callers write to
		return fallback
	}
	value := fallback
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		slog.Warn("[SETTINGS] Ignoring a damaged preference", "key", key, "error", err)
		return fallback
	}
	return value
}

// cached keeps what decode makes of a preference until that changes, for what is read on every frame. All
// callers get the same value, so they must not change it.
func cached[T any](p *prefs, key string, decode func() T) T {
	raw := p.get(key)
	p.mu.Lock()
	known, ok := p.decoded[key]
	p.mu.Unlock()
	if ok && known.raw == raw {
		return known.value.(T)
	}
	value := decode()
	p.mu.Lock()
	p.decoded[key] = decodedPref{raw, value}
	p.mu.Unlock()
	return value
}

// number reads a numeric preference, or fallback if there is none between low and high.
func (p *prefs) number(key string, low, high, fallback float64) float64 {
	n, err := strconv.ParseFloat(p.get(key), 64)
	if err != nil || n < low || n > high {
		return fallback
	}
	return n
}

func (p *prefs) setNumber(key string, n float64) { p.set(key, strconv.FormatFloat(n, 'f', -1, 64)) }

// choice reads a preference that is one of options, the first of which is the default.
func (p *prefs) choice(key string, options ...string) string {
	if v := p.get(key); slices.Contains(options, v) {
		return v
	}
	return options[0]
}

func newID(prefix string) string {
	return fmt.Sprintf("%s-%d-%s", prefix, time.Now().UnixMilli(), strconv.FormatUint(rand.Uint64N(1<<30), 36))
}

const (
	historyKey  = "kermitt:input-history"
	historySize = 15
)

// history is what was typed in a field before, newest first.
func (p *prefs) history(field string) []string {
	return loadJSON(p, historyKey, map[string][]string{})[field]
}

func (p *prefs) editHistory(field string, change func([]string) []string) {
	all := loadJSON(p, historyKey, map[string][]string{})
	all[field] = change(all[field])
	p.setJSON(historyKey, all)
}

// remember puts a value first in a field's history.
func (p *prefs) remember(field, value string) {
	value = strings.TrimSpace(value)
	if utf8.RuneCountInString(value) < 2 {
		return
	}
	p.editHistory(field, func(old []string) []string {
		old = slices.DeleteFunc(old, func(s string) bool { return s == value })
		return append([]string{value}, old[:min(len(old), historySize-1)]...)
	})
}

func (p *prefs) forget(field, value string) {
	p.editHistory(field, func(old []string) []string {
		return slices.DeleteFunc(old, func(s string) bool { return s == value })
	})
}
