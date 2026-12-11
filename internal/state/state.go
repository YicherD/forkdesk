// Package state persists per-workspace UI state with atomic JSON writes.
package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const stateVersion = 1

// ACPTabState is one persisted ACP conversation tab.
type ACPTabState struct {
	ID          string            `json:"id"`
	Title       string            `json:"title,omitempty"`
	TitleLocked bool              `json:"title_locked,omitempty"`
	Sessions    map[string]string `json:"sessions,omitempty"`
	Transcript  json.RawMessage   `json:"transcript,omitempty"`
}

// AgentConfig is one configured ACP server.
type AgentConfig struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// WorkspaceState is everything remembered about one workspace root.
type WorkspaceState struct {
	Version       int               `json:"version"`
	Dock          json.RawMessage   `json:"dock,omitempty"`
	Expanded      []string          `json:"expanded,omitempty"`
	ActiveFile    string            `json:"active_file,omitempty"`
	EditorFile    string            `json:"editor_file,omitempty"`
	PreviewFiles  []string          `json:"preview_files,omitempty"`
	EditorFiles   []string          `json:"editor_files,omitempty"`
	ActivePreview int               `json:"active_preview,omitempty"`
	ActiveEditor  int               `json:"active_editor,omitempty"`
	Shell         string            `json:"shell,omitempty"`
	Agents        []AgentConfig     `json:"agents,omitempty"`
	ActiveAgent   string            `json:"active_agent,omitempty"`
	Sessions      map[string]string `json:"sessions,omitempty"`
	ACPConfig     map[string]string `json:"acp_config,omitempty"`
	ACPTabs       []ACPTabState     `json:"acp_tabs,omitempty"`
	ActiveTab     string            `json:"active_tab,omitempty"`
	Transcript    json.RawMessage   `json:"transcript,omitempty"`
	UpdatedAt     time.Time         `json:"updated_at,omitempty"`
}

const (
	indexFile       = "workspace.json"
	legacyIndexFile = "index.json"
)

// WorkspaceIndex is the global index; per-workspace state lives in workspaces/.
type WorkspaceIndex struct {
	Version    int               `json:"version"`
	Active     string            `json:"active,omitempty"`
	Workspaces []string          `json:"workspaces"`
	Files      map[string]string `json:"files,omitempty"`
}

type Store struct{ dir string }

// Open creates the storage directory; an empty dir uses LOCALAPPDATA.
func Open(dir string) (*Store, error) {
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, "Forkdesk")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, err
	}
	return &Store{dir: abs}, nil
}

func (s *Store) Dir() string { return s.dir }

func key(root string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	return hex.EncodeToString(sum[:16])
}

func (s *Store) path(root string) string {
	return filepath.Join(s.dir, "workspaces", key(root)+".json")
}

// Load returns a zero state when nothing has been saved yet.
func (s *Store) Load(root string) (WorkspaceState, error) {
	var st WorkspaceState
	data, err := os.ReadFile(s.path(root))
	if os.IsNotExist(err) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("state %q: %w", root, err)
	}
	return st, nil
}

func writeAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// Save writes one workspace and refreshes the recent-workspaces index.
func (s *Store) Save(root string, st WorkspaceState) error {
	st.Version = stateVersion
	st.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(s.path(root), data); err != nil {
		return err
	}
	idx, err := s.loadIndex()
	if err != nil {
		return err
	}
	out := []string{filepath.Clean(root)}
	for _, r := range idx.Workspaces {
		if r != filepath.Clean(root) {
			out = append(out, r)
		}
	}
	if len(out) > 20 {
		out = out[:20]
	}
	idx.Workspaces = out
	idx.Active = filepath.Clean(root)
	if idx.Files == nil {
		idx.Files = map[string]string{}
	}
	idx.Files[idx.Active] = filepath.ToSlash(filepath.Join("workspaces", key(root)+".json"))
	return s.saveIndex(idx)
}

func (s *Store) loadIndex() (WorkspaceIndex, error) {
	var idx WorkspaceIndex
	data, err := os.ReadFile(filepath.Join(s.dir, indexFile))
	if os.IsNotExist(err) {
		// Migrate the legacy index.json once; keep every workspace file intact.
		legacy, err := os.ReadFile(filepath.Join(s.dir, legacyIndexFile))
		if os.IsNotExist(err) {
			idx.Version, idx.Files = stateVersion, map[string]string{}
			return idx, nil
		}
		if err != nil {
			return idx, err
		}
		var old struct {
			Version    int      `json:"version"`
			Workspaces []string `json:"workspaces"`
		}
		if err := json.Unmarshal(legacy, &old); err != nil {
			return idx, err
		}
		idx.Version, idx.Workspaces = stateVersion, old.Workspaces
		if len(idx.Workspaces) > 0 {
			idx.Active = idx.Workspaces[0]
		}
		if err := s.saveIndex(idx); err != nil {
			return idx, err
		}
		_ = os.Remove(filepath.Join(s.dir, legacyIndexFile))
		return idx, nil
	}
	if err != nil {
		return idx, err
	}
	if err := json.Unmarshal(data, &idx); err != nil {
		return idx, err
	}
	if idx.Files == nil {
		idx.Files = map[string]string{}
	}
	return idx, nil
}

func (s *Store) saveIndex(idx WorkspaceIndex) error {
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(s.dir, indexFile), data)
}

// Latest returns the most recently saved workspace root.
func (s *Store) Latest() (string, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return "", err
	}
	if idx.Active != "" {
		return idx.Active, nil
	}
	if len(idx.Workspaces) > 0 {
		return idx.Workspaces[0], nil
	}
	return "", nil
}

// ConfigFile returns the per-workspace config path relative to the state dir.
func (s *Store) ConfigFile(root string) (string, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return "", err
	}
	if path := idx.Files[filepath.Clean(root)]; path != "" {
		return path, nil
	}
	return filepath.ToSlash(filepath.Join("workspaces", key(root)+".json")), nil
}

// Recent lists the most recently saved workspace roots.
func (s *Store) Recent() ([]string, error) {
	idx, err := s.loadIndex()
	if err != nil {
		return nil, err
	}
	return idx.Workspaces, nil
}
