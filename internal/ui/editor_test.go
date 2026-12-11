package ui

import (
	"os"
	"path/filepath"
	"testing"

	"forkdesk/internal/workspace"
)

func TestEditorOpenAndSave(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(ws.Root, "a.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := newEditorPanel(ws, nil)
	e.Open("a.txt")
	f := e.current()
	if e.Path() != "a.txt" || f == nil || f.view.Value() != "hello" {
		t.Fatalf("open: %q", e.Path())
	}
	f.view.SetValue("world")
	f.dirty = true
	if err := e.Save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "world" || f.dirty {
		t.Fatalf("save: %q dirty=%v err=%v", data, f.dirty, err)
	}
	// Opening another file keeps both tabs.
	e.Open("b.txt")
	if len(e.Paths()) != 2 {
		t.Fatalf("paths: %v", e.Paths())
	}
	e.closeTab(0)
	if len(e.Paths()) != 1 || e.Path() != "b.txt" {
		t.Fatalf("after close: %v", e.Paths())
	}
}
