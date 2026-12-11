package ui

import (
	"encoding/json"
	"testing"

	"forkdesk/internal/state"
	"forkdesk/internal/workspace"
)

func TestNewTabIDDoesNotCollideWithRestoredTabs(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr1, _ := json.Marshal(map[string]any{"messages": []any{map[string]any{"role": "user", "text": "问题一"}}})
	tr2, _ := json.Marshal(map[string]any{"messages": []any{map[string]any{"role": "user", "text": "问题二"}}})
	saved := []state.ACPTabState{
		{ID: "tab-1", Title: "问题一", Transcript: tr1},
		{ID: "tab-2", Title: "问题二", Transcript: tr2},
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect([]state.AgentConfig{{ID: "a", Name: "A", Command: "missing.exe acp"}}, "a", nil, nil, saved, "tab-2", nil)
	if p.tabSeq < 2 {
		t.Fatalf("counter not advanced past restored tabs: seq=%d", p.tabSeq)
	}
	p.newTab()
	unique := map[string]bool{}
	for _, id := range p.tabOrder {
		if unique[id] {
			t.Fatalf("duplicate tab ID %q in %v", id, p.tabOrder)
		}
		unique[id] = true
	}
	if len(p.snapshots) != len(p.tabOrder) {
		t.Fatalf("snapshots=%d but tabOrder=%d", len(p.snapshots), len(p.tabOrder))
	}
	// The new tab must have its own empty conversation, not a copy of a
	// restored one.
	if len(p.conv.Messages) != 0 {
		t.Fatalf("new tab inherited messages: %+v", p.conv.Messages)
	}
	for _, id := range p.tabOrder {
		if id == p.activeTab {
			continue // the active tab intentionally shares p.conv
		}
		if snap := p.snapshots[id]; snap.conv == p.conv {
			t.Fatalf("tab %s shares the new tab's conversation", id)
		}
	}
}
