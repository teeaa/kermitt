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
	mu       sync.RWMutex
	path     string
	settings AppSettings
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

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.settings, "", "  ")
	if err != nil {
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

// SetLastContext persists the active context and returns its previously saved namespace (if any).
func (s *Store) SetLastContext(contextName string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.settings.LastContext = contextName
	savedNs := s.settings.ContextNamespaces[contextName]
	if savedNs != "" {
		s.settings.LastNamespace = savedNs
	}
	return savedNs, s.saveLocked()
}

// SetLastNamespace persists the active namespace globally and for the given context.
func (s *Store) SetLastNamespace(contextName, namespace string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.settings.LastNamespace = namespace
	if contextName != "" {
		if s.settings.ContextNamespaces == nil {
			s.settings.ContextNamespaces = make(map[string]string)
		}
		s.settings.ContextNamespaces[contextName] = namespace
	}
	return s.saveLocked()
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

// PatchPreferences merges key-value string preferences into the store and persists atomically.
// A nil/empty value deletes the preference only if explicitly requested via DeletePreference.
func (s *Store) PatchPreferences(patch map[string]string) error {
	if len(patch) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.settings.Preferences == nil {
		s.settings.Preferences = make(map[string]string)
	}
	for k, v := range patch {
		if k == "" {
			continue
		}
		s.settings.Preferences[k] = v
	}
	return s.saveLocked()
}

// DeletePreference removes a single preference key and persists.
func (s *Store) DeletePreference(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.settings.Preferences == nil {
		return nil
	}
	delete(s.settings.Preferences, key)
	return s.saveLocked()
}
