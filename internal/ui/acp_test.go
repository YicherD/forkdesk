package ui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/window"

	"forkdesk/internal/acp"
	"forkdesk/internal/config"
	"forkdesk/internal/conversation"
	"forkdesk/internal/state"
	"forkdesk/internal/workspace"
)

func linePtr(v uint32) *uint32 { return &v }

func TestACPHostFileAccess(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\ntwo\r\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := acpHost{ws: ws}
	got, err := h.ReadText("a.txt", linePtr(2), linePtr(2))
	if err != nil || got != "two\nthree" {
		t.Fatalf("ReadText = %q, %v", got, err)
	}
	if _, err := h.ReadText("a.txt", linePtr(99), nil); err == nil {
		t.Fatal("out-of-range line accepted")
	}
	if _, err := h.ReadText("../secret", nil, nil); err == nil {
		t.Fatal("path escape accepted")
	}
	if err := h.WriteText("new.txt", "hi"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "new.txt"))
	if err != nil || string(data) != "hi" {
		t.Fatalf("WriteText = %q, %v", data, err)
	}
}

func TestACPHostRejectsSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	h := acpHost{ws: ws}
	if _, err := h.ReadText("link.txt", nil, nil); err == nil {
		t.Fatal("symlink escape accepted")
	}
}

func TestACPPanelConstruction(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	if p.client != nil || p.sessionID != "" {
		t.Fatal("panel should start disconnected")
	}
	if len(p.Transcript()) != 0 || len(p.Sessions()) != 0 {
		t.Fatalf("unexpected saved state: %s %v", p.Transcript(), p.Sessions())
	}
}

func TestACPConnectIsLazy(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect([]state.AgentConfig{{ID: "a", Name: "A", Command: "missing-agent.exe acp"}}, "a", nil, nil, nil, "", nil)
	if p.client != nil || p.sessionID != "" {
		t.Fatal("Connect must not start an ACP server")
	}
}

func TestACPTabsAndClearContext(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect([]state.AgentConfig{{ID: "a", Name: "A", Command: "missing.exe acp"}}, "a", nil, nil, nil, "", nil)
	if len(p.tabOrder) != 1 || p.activeTab == "" {
		t.Fatalf("initial tabs: %v", p.tabOrder)
	}
	p.conv.Add(conversation.User, "先有一条消息")
	p.snapshotCurrent()
	p.newTab()
	if len(p.tabOrder) != 2 {
		t.Fatalf("new tab: %v", p.tabOrder)
	}
	if p.tabs.Value() != 1 {
		t.Fatalf("new tab not selected: %d", p.tabs.Value())
	}
	p.conv.Add(conversation.User, "第一条消息")
	p.clearContext()
	for _, m := range p.conv.Messages {
		if m.Role == conversation.User {
			t.Fatal("clearContext kept user messages")
		}
	}
	p.selectTab(0)
	if p.activeTab == "" || p.tabs.Value() != 0 {
		t.Fatalf("selectTab lost active tab: %q %d", p.activeTab, p.tabs.Value())
	}
	if len(p.TabsState()) != 2 {
		t.Fatalf("persisted tabs: %d", len(p.TabsState()))
	}
}

func TestACPApplyUpdateStreaming(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect([]state.AgentConfig{{ID: "a", Name: "A", Command: "missing.exe acp"}}, "a", nil, nil, nil, "", nil)
	p.sessionID = "session-1"
	raw := json.RawMessage(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"模型回复"}}`)
	p.applyUpdate("session-1", raw)
	if len(p.views) != 1 || p.views[0].text != "模型回复" {
		t.Fatalf("views: %+v", p.views)
	}
	if len(p.Transcript()) == 0 {
		t.Fatal("transcript not updated")
	}
}

func TestUseServerResetsPerAgentState(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	agents := []state.AgentConfig{
		{ID: "a", Name: "A", Command: "missing-a.exe acp"},
		{ID: "b", Name: "B", Command: "missing-b.exe acp"},
	}
	p.Connect(agents, "a", nil, nil, nil, "", nil)
	// Simulate a prompt in flight on agent A, then switch to B.
	p.busy = true
	p.sessionID = "stale-session"
	p.usedTokens, p.windowTokens = 100, 200
	p.approval = &approval{reply: make(chan string, 1)}
	p.useServer(1)
	if p.busy {
		t.Fatal("busy stayed true after switching agent")
	}
	if p.sessionID != "" || p.usedTokens != 0 || p.windowTokens != 0 {
		t.Fatalf("stale session state: %q %d/%d", p.sessionID, p.usedTokens, p.windowTokens)
	}
	if p.approval != nil {
		t.Fatal("pending approval survived agent switch")
	}
	if p.active != 1 || p.agents[p.active].ID != "b" {
		t.Fatalf("active agent index = %d", p.active)
	}
}

func TestCloseActiveUsesTabIndexNotAgentIndex(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	agents := []state.AgentConfig{
		{ID: "a", Name: "A", Command: "missing-a.exe acp"},
		{ID: "b", Name: "B", Command: "missing-b.exe acp"},
	}
	p.Connect(agents, "b", nil, nil, nil, "", nil)
	if p.active != 1 {
		t.Fatalf("agent index = %d, want 1", p.active)
	}
	p.conv.Add(conversation.User, "first tab")
	p.snapshotCurrent()
	p.newTab()
	p.conv.Add(conversation.User, "second tab")
	p.snapshotCurrent()
	p.selectTab(0)
	second := p.tabOrder[1]
	p.CloseActive()
	if len(p.tabOrder) != 1 || p.tabOrder[0] != second || p.activeTab != second {
		t.Fatalf("closed wrong tab: tabs=%v active=%q", p.tabOrder, p.activeTab)
	}
}

func TestToolCallUpdatesReplaceCard(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect([]state.AgentConfig{{ID: "a", Name: "A", Command: "missing.exe acp"}}, "a", nil, nil, nil, "", nil)
	p.sessionID = "session-1"
	p.applyUpdate("session-1", json.RawMessage(`{"sessionUpdate":"tool_call","toolCallId":"tc-1","title":"读取文件","status":"pending"}`))
	p.applyUpdate("session-1", json.RawMessage(`{"sessionUpdate":"tool_call_update","toolCallId":"tc-1","status":"completed"}`))
	p.applyUpdate("session-1", json.RawMessage(`{"sessionUpdate":"tool_call_update","toolCallId":"tc-2","title":"写入文件","status":"pending"}`))
	tools := 0
	for _, m := range p.conv.Messages {
		if m.Role != conversation.Tool {
			continue
		}
		tools++
		if m.ToolCallID == "tc-1" && m.Status != "completed" {
			t.Fatalf("first tool call not updated: %+v", m)
		}
	}
	if tools != 2 {
		t.Fatalf("tool cards = %d, want 2", tools)
	}
	if len(p.views) != 2 || p.views[0].status != "completed" {
		t.Fatalf("tool views: %+v", p.views)
	}
}

func TestTabRenameOverlayFocusAndCommit(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect([]state.AgentConfig{{ID: "a", Name: "A", Command: "missing.exe acp"}}, "a", nil, nil, nil, "", nil)
	h := window.OpenHeadless(window.Options{Content: el.Root(p)})
	defer h.Close()
	h.Render()
	snap := p.snapshots[p.activeTab]
	snap.titleView.startEdit()
	h.Render()
	if _, err := h.Find("重命名会话"); err != nil {
		t.Fatalf("rename overlay not visible: %v", err)
	}
	if err := h.Press("mod+a"); err != nil {
		t.Fatalf("select all: %v", err)
	}
	if err := h.Type("新名称"); err != nil {
		t.Fatalf("type: %v", err)
	}
	if err := h.Press("enter"); err != nil {
		t.Fatalf("press enter: %v", err)
	}
	h.Render()
	if p.renaming != nil {
		t.Fatal("rename overlay stayed open after submit")
	}
	if snap.title != "新名称" || !snap.titleLocked {
		t.Fatalf("rename: %q locked=%v", snap.title, snap.titleLocked)
	}
	// Clicking outside an open editor cancels it without changing the title.
	// Escape and the cancel button both dismiss the editor without renaming.
	for _, cancel := range []func() error{
		func() error { return h.Press("escape") },
		func() error { return h.Click("取消") },
	} {
		snap.titleView.startEdit()
		h.Render()
		if err := cancel(); err != nil {
			t.Fatalf("cancel: %v", err)
		}
		h.Render()
		if p.renaming != nil || snap.title != "新名称" {
			t.Fatalf("cancel: renaming=%v title=%q", p.renaming, snap.title)
		}
	}
}

func TestTabTitleRenameLocksAutoTitle(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agents := []state.AgentConfig{{ID: "a", Name: "A", Command: "missing.exe acp"}}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect(agents, "a", nil, nil, nil, "", nil)
	snap := p.snapshots[p.activeTab]
	if snap.titleView == nil {
		t.Fatal("tab has no title view")
	}
	snap.titleView.startEdit()
	p.commitRename(p.activeTab, "我的方案")
	if snap.title != "我的方案" || !snap.titleLocked {
		t.Fatalf("rename: %q locked=%v", snap.title, snap.titleLocked)
	}
	p.conv.Add(conversation.User, "后续消息")
	p.changed()
	if snap.title != "我的方案" {
		t.Fatalf("auto title overwrote manual title: %q", snap.title)
	}
	saved := p.TabsState()
	if len(saved) != 1 || !saved[0].TitleLocked || saved[0].Title != "我的方案" {
		t.Fatalf("persisted tabs: %+v", saved)
	}
	p2 := newACPPanel(ws.Root, ws, nil)
	p2.Connect(agents, "a", nil, nil, saved, saved[0].ID, nil)
	snap2 := p2.snapshots[saved[0].ID]
	p2.conv.Add(conversation.User, "再一条")
	p2.changed()
	if !snap2.titleLocked || snap2.title != "我的方案" {
		t.Fatalf("restored title: %q locked=%v", snap2.title, snap2.titleLocked)
	}
}

func TestExportCurrentWritesMarkdown(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect([]state.AgentConfig{{ID: "a", Name: "A", Command: "missing.exe acp"}}, "a", nil, nil, nil, "", nil)
	p.conv.Add(conversation.User, "问题一")
	p.conv.Add(conversation.Agent, "回答一")
	p.ExportCurrent()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".md") || !strings.Contains(name, "_") {
			continue
		}
		stamp := strings.TrimSuffix(strings.SplitN(name, "_", 2)[1], ".md")
		if len(stamp) != 14 {
			t.Fatalf("bad export filename: %q", name)
		}
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(data)
		if !strings.Contains(text, "问题一") || !strings.Contains(text, "回答一") || !strings.Contains(text, "## 我") {
			t.Fatalf("export content: %s", text)
		}
		found = true
	}
	if !found {
		t.Fatal("no export file written")
	}
}

func TestConfigOptionLabel(t *testing.T) {
	v := acp.ConfigOptionValue{Value: "hy4std", Name: "Hy4", Description: "x0.29 credits"}
	if got := configOptionLabel("model", v); got != "Hy4 (x0.29 credits)" {
		t.Fatalf("model label = %q", got)
	}
	if got := configOptionLabel("mode", v); got != "Hy4" {
		t.Fatalf("non-model label = %q", got)
	}
	if got := configOptionLabel("model", acp.ConfigOptionValue{Value: "free", Name: "Free"}); got != "Free" {
		t.Fatalf("no-description label = %q", got)
	}
}

func TestUsageText(t *testing.T) {
	p := &acpPanel{}
	if got := p.usageText(); got != "—\n—" {
		t.Fatalf("empty usage = %q", got)
	}
	p.usedTokens, p.windowTokens = 12_300, 1_000_000
	if got := p.usageText(); got != "12.3k\n1.0M" {
		t.Fatalf("usage = %q", got)
	}
	p.sessionID = "s"
	p.applyUpdate("s", json.RawMessage(`{"sessionUpdate":"usage_update","used":4096,"size":131072}`))
	if got := p.usageText(); got != "4.1k\n131.1k" {
		t.Fatalf("updated usage = %q", got)
	}
}

func TestACPAgentsFromConfig(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	agents := config.ToAgents(config.Default().ACPServers)
	p := newACPPanel(ws.Root, ws, nil)
	p.Connect(agents, agents[0].ID, nil, nil, nil, "", nil)
	if len(p.agents) != 1 {
		t.Fatalf("agents = %+v", p.agents)
	}
	if p.agents[0].Name != "OpenCode" || p.agents[0].Command != config.DefaultAgentCommand()+" acp" {
		t.Fatalf("agent = %+v", p.agents[0])
	}
	if p.serverSelect.Len() != 1 {
		t.Fatalf("agent select options = %d", p.serverSelect.Len())
	}
}

func TestACPConfigOptions(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := newACPPanel(ws.Root, ws, nil)
	p.agents = []state.AgentConfig{{ID: "a", Name: "OpenCode", Command: "opencode acp"}}
	p.active = 0
	options := []acp.ConfigOption{
		{ID: "model", Category: "model", CurrentValue: "hy4", Options: []acp.ConfigOptionValue{{Value: "hy4", Name: "Hy4 flash Free"}}},
		{ID: "mode", Category: "mode", CurrentValue: "build", Options: []acp.ConfigOptionValue{{Value: "build", Name: "Build"}}},
		{ID: "effort", Category: "thought_level", CurrentValue: "none", Options: []acp.ConfigOptionValue{{Value: "none", Name: "None"}}},
	}
	p.applyConfigOptions(options)
	if p.serverSelect.Value() != "" {
		t.Fatalf("server select should stay empty until connected: %q", p.serverSelect.Value())
	}
	p.client = &acp.Client{} // simulate a connected panel
	p.applyConfigOptions(options)
	for _, tc := range []struct {
		got, want string
	}{
		{p.serverSelect.Value(), "a"},
		{p.modelSelect.Value(), "hy4"},
		{p.modeSelect.Value(), "build"},
		{p.thoughtSelect.Value(), "none"},
	} {
		if tc.got != tc.want {
			t.Fatalf("select = %q, want %q", tc.got, tc.want)
		}
	}
	p.configPrefs["model"] = "plan-model"
	options[0].Options = append(options[0].Options, acp.ConfigOptionValue{Value: "plan-model", Name: "Other"})
	p.applyConfigOptions(options)
	if p.modelSelect.Value() != "plan-model" {
		t.Fatalf("saved preference ignored: %q", p.modelSelect.Value())
	}
}
