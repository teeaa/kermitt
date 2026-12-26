package settings

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// AppSettings holds persistent application state that survives restarts.
type AppSettings struct {
	LastContext       string            `json:"lastContext,omitempty"`
	LastNamespace     string            `json:"lastNamespace,omitempty"`
	ContextNamespaces map[string]string `json:"contextNamespaces,omitempty"`
	Preferences       map[string]string `json:"preferences,omitempty"`
}

// Store manages atomic persistence of AppSettings to disk.
type Store struct {
	saving sync.Mutex // held during a write, which keeps writes in order; taken before mu

	mu       sync.RWMutex
	path     string
	settings AppSettings
	unsaved  bool // settings holds a change that is not on disk
}

// DefaultSettingsPath returns the OS-specific settings.json path inside the kermitt config directory.
func DefaultSettingsPath() string {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "kermitt-settings.json"
	}
	dir := filepath.Join(configDir, "kermitt")
	_ = os.MkdirAll(dir, 0o755)
	return filepath.Join(dir, "settings.json")
}

// NewStore loads or initializes a Store at the default OS config path.
func NewStore() *Store {
	return NewStoreAt(DefaultSettingsPath())
}

// NewStoreAt loads or initializes a Store at an explicit file path.
func NewStoreAt(path string) *Store {
	s := &Store{
		path: path,
		settings: AppSettings{
			ContextNamespaces: make(map[string]string),
			Preferences:       make(map[string]string),
		},
	}
	s.load()
	return s
}

func (s *Store) load() {
	data, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var loaded AppSettings
	if err := json.Unmarshal(data, &loaded); err != nil {
		backup := fmt.Sprintf("%s.damaged-%s", s.path, time.Now().Format("20060102-150405"))
		slog.Warn("[SETTINGS] Failed to parse persisted settings; starting fresh", "path", s.path, "backup", backup, "error", err)
		if err := os.Rename(s.path, backup); err != nil {
			slog.Error("[SETTINGS] Failed to back up damaged settings", "path", s.path, "error", err)
		}
		return
	}
	if loaded.ContextNamespaces == nil {
		loaded.ContextNamespaces = make(map[string]string)
	}
	if loaded.Preferences == nil {
		loaded.Preferences = make(map[string]string)
	}
	s.settings = loaded
}

// update makes a change and writes the settings to disk, during which they can be read. If writing fails, the
// change still holds until the app quits, and the next Flush writes it too.
func (s *Store) update(change func(*AppSettings)) error {
	s.change(change)
	return s.Flush()
}

func (s *Store) change(change func(*AppSettings)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.settings)
	s.unsaved = true
}

// Flush writes the changes that are not on disk yet, if any, and waits for a write that is under way.
func (s *Store) Flush() error {
	s.saving.Lock()
	defer s.saving.Unlock()
	s.mu.Lock()
	if !s.unsaved {
		s.mu.Unlock()
		return nil
	}
	data, err := json.MarshalIndent(s.settings, "", "  ")
	s.unsaved = false
	s.mu.Unlock()
	if err == nil {
		err = s.write(data)
	}
	if err != nil {
		s.mu.Lock()
		s.unsaved = true
		s.mu.Unlock()
	}
	return err
}

func (s *Store) write(data []byte) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	tmpPath := s.path + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, s.path)
}

// Get returns a defensive copy of the current AppSettings.
func (s *Store) Get() AppSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cp := AppSettings{
		LastContext:       s.settings.LastContext,
		LastNamespace:     s.settings.LastNamespace,
		ContextNamespaces: make(map[string]string, len(s.settings.ContextNamespaces)),
		Preferences:       make(map[string]string, len(s.settings.Preferences)),
	}
	for k, v := range s.settings.ContextNamespaces {
		cp.ContextNamespaces[k] = v
	}
	for k, v := range s.settings.Preferences {
		cp.Preferences[k] = v
	}
	return cp
}

// SetLastContext persists the active context and returns its previously saved namespace (if any), also when
// persisting fails.
func (s *Store) SetLastContext(contextName string) (savedNs string, err error) {
	err = s.update(func(a *AppSettings) {
		a.LastContext = contextName
		savedNs = a.ContextNamespaces[contextName]
		a.LastNamespace = savedNs // also if there is none, or it would open in that of the previous context
	})
	return savedNs, err
}

// SetLastNamespace persists the active namespace globally and for the given context.
func (s *Store) SetLastNamespace(contextName, namespace string) error {
	return s.update(func(a *AppSettings) {
		a.LastNamespace = namespace
		if contextName != "" {
			if a.ContextNamespaces == nil {
				a.ContextNamespaces = make(map[string]string)
			}
			a.ContextNamespaces[contextName] = namespace
		}
	})
}

// GetNamespaceForContext returns the saved namespace for a specific context, or "" if none saved.
func (s *Store) GetNamespaceForContext(contextName string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if contextName != "" {
		if ns, ok := s.settings.ContextNamespaces[contextName]; ok && ns != "" {
			return ns
		}
		if s.settings.LastContext == contextName && s.settings.LastNamespace != "" {
			return s.settings.LastNamespace
		}
	}
	return ""
}

// Preference returns a single preference, or "" if it is not set.
func (s *Store) Preference(key string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings.Preferences[key]
}

// SetPreference changes a single preference at once and writes it to disk in the background, so that the
// interface doesn't wait for that. Changes made during a write go to disk together. Flush waits for them.
func (s *Store) SetPreference(key, value string) {
	s.change(func(a *AppSettings) {
		if a.Preferences == nil {
			a.Preferences = make(map[string]string)
		}
		a.Preferences[key] = value
	})
	go func() {
		if err := s.Flush(); err != nil {
			slog.Warn("[SETTINGS] Could not save a preference", "key", key, "error", err)
		}
	}()
}
