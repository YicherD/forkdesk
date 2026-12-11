package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChildrenAndPaths(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"z.txt", "a.md", "dir/b.txt", ".git/config", "vendor/lib.go"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	items, err := ws.Children("")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].Rel != "dir" || items[1].Rel != "a.md" || items[2].Rel != "z.txt" {
		t.Fatalf("unexpected children: %+v", items)
	}
	if full, err := ws.Full("dir/b.txt"); err != nil || full != filepath.Join(root, "dir", "b.txt") {
		t.Fatalf("Full: %q, %v", full, err)
	}
	if _, err := ws.Full("../escape.txt"); err == nil {
		t.Fatal("expected escape to be rejected")
	}
	if rel, err := ws.Rel(filepath.Join(root, "dir", "b.txt")); err != nil || rel != "dir/b.txt" {
		t.Fatalf("Rel: %q, %v", rel, err)
	}
}
