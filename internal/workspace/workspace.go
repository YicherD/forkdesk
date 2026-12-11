// Package workspace models the directory Forkdesk edits and previews.
// Paths used by the UI are slash-separated and relative to the root.
package workspace

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Entry is one child of a directory.
type Entry struct {
	Name    string
	Rel     string
	IsDir   bool
	Size    int64
	ModTime time.Time
}

var ignored = map[string]bool{
	".git": true, ".svn": true, ".hg": true, ".idea": true, ".vscode": true,
	"node_modules": true, "vendor": true, "target": true, "bin": true, "obj": true,
}

type Workspace struct {
	Root string
}

func Open(root string) (*Workspace, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%q is not a directory", abs)
	}
	return &Workspace{Root: abs}, nil
}

// Full maps a relative UI path to an absolute path, rejecting escapes.
func (w *Workspace) Full(rel string) (string, error) {
	if rel == "" || rel == "." {
		return w.Root, nil
	}
	var full string
	if filepath.IsAbs(rel) {
		full = filepath.Clean(rel)
	} else {
		full = filepath.Join(w.Root, filepath.FromSlash(strings.TrimPrefix(rel, "/")))
	}
	r, err := filepath.Rel(w.Root, full)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path outside workspace: %q", rel)
	}
	return full, nil
}

// Rel converts an absolute path inside the workspace to a UI path.
func (w *Workspace) Rel(full string) (string, error) {
	rel, err := filepath.Rel(w.Root, full)
	if err != nil {
		return "", err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path outside workspace: %q", full)
	}
	return filepath.ToSlash(rel), nil
}

// Children lists one directory, directories first, then files by name.
func (w *Workspace) Children(rel string) ([]Entry, error) {
	full, err := w.Full(rel)
	if err != nil {
		return nil, err
	}
	items, err := os.ReadDir(full)
	if err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(items))
	for _, item := range items {
		name := item.Name()
		if ignored[name] || strings.HasPrefix(name, ".") {
			continue
		}
		info, err := item.Info()
		if err != nil {
			continue
		}
		child := rel
		if child != "" && child != "." {
			child += "/"
		}
		out = append(out, Entry{
			Name: name, Rel: child + name, IsDir: info.IsDir(),
			Size: info.Size(), ModTime: info.ModTime(),
		})
	}
	slices.SortFunc(out, func(a, b Entry) int {
		if a.IsDir != b.IsDir {
			if a.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

// Stat returns metadata for one relative path.
func (w *Workspace) Stat(rel string) (fs.FileInfo, error) {
	full, err := w.Full(rel)
	if err != nil {
		return nil, err
	}
	return os.Stat(full)
}
