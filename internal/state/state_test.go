package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestIndexMigrationAndWorkspaceFile(t *testing.T) {
	dir := t.TempDir()
	root := t.TempDir()
	legacy, _ := json.Marshal(map[string]any{"version": 1, "workspaces": []string{root}})
	if err := os.WriteFile(filepath.Join(dir, legacyIndexFile), legacy, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	latest, err := st.Latest()
	if err != nil || latest != root {
		t.Fatalf("latest=%q err=%v", latest, err)
	}
	if _, err := os.Stat(filepath.Join(dir, indexFile)); err != nil {
		t.Fatalf("workspace.json missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacyIndexFile)); !os.IsNotExist(err) {
		t.Fatalf("legacy index still present: %v", err)
	}
	if err := st.Save(root, WorkspaceState{}); err != nil {
		t.Fatal(err)
	}
	path, err := st.ConfigFile(root)
	if err != nil || path == "" {
		t.Fatalf("config file=%q err=%v", path, err)
	}
}

func TestSaveLoadAndRecent(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	want := WorkspaceState{
		Expanded:    []string{"src", "docs"},
		ActiveFile:  "README.md",
		ActiveAgent: "opencode acp",
	}
	want.Dock = json.RawMessage(`{"version":2,"LeftSize":240}`)
	if err := st.Save(root, want); err != nil {
		t.Fatal(err)
	}
	got, err := st.Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != stateVersion || got.ActiveFile != want.ActiveFile || got.ActiveAgent != want.ActiveAgent {
		t.Fatalf("round trip: %+v", got)
	}
	var gotDock, wantDock any
	if json.Unmarshal(got.Dock, &gotDock) != nil || json.Unmarshal(want.Dock, &wantDock) != nil || !reflect.DeepEqual(gotDock, wantDock) {
		t.Fatalf("dock: %s", got.Dock)
	}
	recent, err := st.Recent()
	if err != nil || len(recent) != 1 || recent[0] != root {
		t.Fatalf("recent: %v, %v", recent, err)
	}
}
