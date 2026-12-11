package ui

import (
	"os"
	"path/filepath"
	"testing"

	"forkdesk/internal/workspace"
)

func TestPreviewTabs(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.md", "b.txt"} {
		if err := os.WriteFile(filepath.Join(ws.Root, name), []byte("# hi\nbody\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := newPreviewPanel(ws, nil)
	p.Open("a.md")
	p.Open("b.txt")
	if len(p.Paths()) != 2 || p.Path() != "b.txt" {
		t.Fatalf("open: %v active=%q", p.Paths(), p.Path())
	}
	p.Open("a.md")
	if p.Path() != "a.md" || p.ActiveIndex() != 0 {
		t.Fatalf("reopen selected wrong tab: %q %d", p.Path(), p.ActiveIndex())
	}
	p.closeTab(0)
	if len(p.Paths()) != 1 || p.Path() != "b.txt" {
		t.Fatalf("close: %v active=%q", p.Paths(), p.Path())
	}
}

func TestExpandTabs(t *testing.T) {
	if got := expandTabs("a\tb", 4); got != "a   b" {
		t.Fatalf("expandTabs = %q", got)
	}
	if got := expandTabs("ab\tc", 4); got != "ab  c" {
		t.Fatalf("expandTabs = %q", got)
	}
}

func TestSameEntries(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Root, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := ws.Children("")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ws.Children("")
	if err != nil {
		t.Fatal(err)
	}
	if !sameEntries(a, b) {
		t.Fatal("identical listings differ")
	}
	if err := os.WriteFile(filepath.Join(ws.Root, "b.txt"), []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := ws.Children("")
	if err != nil {
		t.Fatal(err)
	}
	if sameEntries(a, c) {
		t.Fatal("new file not detected")
	}
}
