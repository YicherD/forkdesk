//go:build windows

package watch

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWatcherReportsNewFile(t *testing.T) {
	dir := t.TempDir()
	changes := make(chan []string, 8)
	w := New(func(_ string, names []string) {
		select {
		case changes <- names:
		default:
		}
	})
	defer w.Close()
	w.Add(dir)

	name := "new.txt"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(3 * time.Second)
	for {
		select {
		case names := <-changes:
			for _, n := range names {
				if n == name {
					return
				}
			}
		case <-deadline:
			t.Fatal("no change notification")
		}
	}
}

func TestWatcherRemoveIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	w := New(nil)
	w.Add(dir)
	w.Remove(dir)
	w.Remove(dir)
	w.Close()
}
