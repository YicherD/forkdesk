package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/window"

	"forkdesk/internal/workspace"
)

func TestFileTreeRowScalesWithTextScale(t *testing.T) {
	old := uiScale
	defer func() { uiScale = old }()
	uiScale = 2

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	f := newFileTree(ws, nil, nil)
	h := window.OpenHeadless(window.Options{Content: el.Root(f.view), TextScale: 2})
	defer h.Close()
	h.Render()
	row, err := h.Find("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	if row.Height < 50 {
		t.Fatalf("file tree row height = %d, want ~56", row.Height)
	}
}

func TestFileTreeRefreshesWatchedSubdir(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	f := newFileTree(ws, nil, nil)
	f.Start()
	defer f.watcher.Close()
	f.watcher.Add(sub)
	entries, err := f.ws.Children("sub")
	if err != nil {
		t.Fatal(err)
	}
	f.nodesFor("sub", entries)

	h := window.OpenHeadless(window.Options{Content: el.Root(f.view)})
	defer h.Close()
	h.Render()

	name := "new.txt"
	if err := os.WriteFile(filepath.Join(sub, name), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.Render()
		f.watchMu.Lock()
		found := false
		for _, e := range f.snap["sub"] {
			if e.Rel == "sub/"+name {
				found = true
				break
			}
		}
		f.watchMu.Unlock()
		if found {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("new file in subdir never appeared in the snapshot")
}

func TestFileTreeShowsNewRootFile(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	f := newFileTree(ws, nil, nil)
	f.Start()
	defer f.watcher.Close()

	h := window.OpenHeadless(window.Options{Content: el.Root(f.view)})
	defer h.Close()
	h.Render()

	name := "new.txt"
	if err := os.WriteFile(filepath.Join(root, name), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		h.Render()
		if _, err := h.Find(name); err == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("new root file %q never appeared in the tree", name)
}
