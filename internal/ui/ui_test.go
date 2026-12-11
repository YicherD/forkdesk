package ui

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/kit"
	"github.com/dyike/keel/ui/window"

	"forkdesk/internal/config"
	"forkdesk/internal/state"
	"forkdesk/internal/workspace"
)

func TestPrepareAgentsKeepsConfiguredServers(t *testing.T) {
	servers := config.Default().ACPServers
	if len(servers) != 1 {
		t.Fatalf("default servers: %+v", servers)
	}
	agents, active := prepareAgents(servers, "", nil)
	if len(agents) != 1 || active != config.DefaultAgentCommand() {
		t.Fatalf("agents=%+v active=%q", agents, active)
	}
	agents, active = prepareAgents(servers, "custom-agent --acp", nil)
	if len(agents) != 2 || active != "custom-agent" {
		t.Fatalf("override replaced list: %+v active=%q", agents, active)
	}
	// An override matching the configured command selects it instead of adding.
	override := config.DefaultAgentCommand() + " acp"
	agents, active = prepareAgents(servers, override, nil)
	if len(agents) != 1 || active != config.DefaultAgentCommand() {
		t.Fatalf("override did not select: %+v active=%q", agents, active)
	}
}

func TestStartupWorkspaceHasNoImplicitDefault(t *testing.T) {
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := startupWorkspace(Config{}); got != "" {
		t.Fatalf("fresh startup workspace = %q, want empty", got)
	}
	if got := startupWorkspace(Config{Workspace: "D:/given"}); got != "D:/given" {
		t.Fatalf("CLI workspace = %q", got)
	}
	// Even with a saved recent workspace, startup stays on the welcome page.
	root := t.TempDir()
	if err := st.Save(root, state.WorkspaceState{}); err != nil {
		t.Fatal(err)
	}
	if got := startupWorkspace(Config{}); got != "" {
		t.Fatalf("recent workspace was restored: %q", got)
	}
}

func TestSavedDockSizesSurvive(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := kit.Dock(nil)
	for _, id := range []string{treePanelID, previewPanelID, editorPanelID, acpPanelID, termPanelID} {
		d.Panel(kit.DockPanel{ID: id, Title: id}, kit.DockCenter)
	}
	d.Split(editorPanelID, previewPanelID, kit.DockPlacementBottom)
	l := d.Layout()
	l.LeftSize, l.RightSize = 333, 444
	l.CenterTree.Ratio = 0.7
	panels := make([]kit.DockPanelState, 0, 5)
	for _, id := range []string{treePanelID, previewPanelID, editorPanelID, acpPanelID, termPanelID} {
		panels = append(panels, kit.DockPanelState{ID: id, Title: id})
	}
	data, err := json.Marshal(kit.DockState{Version: 1, Layout: l, Panels: panels})
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root}, ws, st, state.WorkspaceState{Dock: data})
	got := a.dock.Layout()
	if got.LeftSize != 333 || got.RightSize != 444 {
		t.Fatalf("saved sizes lost: left=%v right=%v", got.LeftSize, got.RightSize)
	}
	if got.CenterTree == nil || got.CenterTree.Ratio != 0.7 {
		t.Fatalf("saved split ratio lost: %+v", got.CenterTree)
	}
}

func TestCloseWorkspaceShowsWelcome(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root}, ws, st, state.WorkspaceState{})
	if a.closed {
		t.Fatal("new app should show a workspace")
	}
	a.closeWorkspace()
	if !a.closed {
		t.Fatal("closeWorkspace did not switch to welcome page")
	}
	if a.tree.watcher == nil || a.preview.watcher == nil {
		t.Fatal("watchers missing")
	}
}

func TestWorkspaceToolbarButtonOrder(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root}, ws, st, state.WorkspaceState{})
	h := window.OpenHeadless(window.Options{Content: el.Root(a)})
	defer h.Close()
	h.Render()
	x := func(name string) int {
		t.Helper()
		e, err := h.Find(name)
		if err != nil {
			t.Fatalf("find %q: %v", name, err)
		}
		return e.X
	}
	if open, close, config := x("打开工作区"), x("关闭工作区"), x("配置"); open > close || close > config {
		t.Fatalf("toolbar order: open=%d close=%d config=%d", open, close, config)
	}
}

func TestWelcomeHidesConfigButton(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root}, ws, st, state.WorkspaceState{})
	h := window.OpenHeadless(window.Options{Content: el.Root(a)})
	defer h.Close()
	h.Render()
	if _, err := h.Find("配置"); err != nil {
		t.Fatalf("config button missing while a workspace is open: %v", err)
	}
	a.closeWorkspace()
	h.Render()
	if _, err := h.Find("配置"); err == nil {
		t.Fatal("config button still visible on the welcome page")
	}

	welcome := newWelcomeApp(Config{}, st)
	h2 := window.OpenHeadless(window.Options{Content: el.Root(welcome)})
	defer h2.Close()
	h2.Render()
	if _, err := h2.Find("配置"); err == nil {
		t.Fatal("config button visible on the initial welcome page")
	}
	if _, err := h2.Find("打开工作区"); err != nil {
		t.Fatalf("welcome page has no open button: %v", err)
	}
	welcome.showOpenDialog()
	h2.Render()
	browse, err := h2.Find("浏览")
	if err != nil {
		t.Fatalf("open dialog has no browse button: %v", err)
	}
	input, err := h2.Find("输入目录")
	if err != nil {
		t.Fatalf("open dialog has no path input: %v", err)
	}
	// The semantic tree reports the inner text area, not the 28dp field frame;
	// it must still sit vertically inside the 28dp browse button.
	if browse.Height != 28 || input.Y < browse.Y || input.Y+input.Height > browse.Y+browse.Height {
		t.Fatalf("path input not aligned with browse button: input y=%d h=%d, browse y=%d h=%d",
			input.Y, input.Height, browse.Y, browse.Height)
	}
}

func TestComponentsFollowTextScale(t *testing.T) {
	old := uiScale
	defer func() { uiScale = old }()
	uiScale = 2

	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root, TextScale: 2}, ws, st, state.WorkspaceState{})
	h := window.OpenHeadless(window.Options{Content: el.Root(a), TextScale: 2})
	defer h.Close()
	h.Render()

	open, err := h.Find("打开工作区")
	if err != nil {
		t.Fatal(err)
	}
	if open.Height < 50 {
		t.Fatalf("toolbar button height = %d, want ~56", open.Height)
	}
	a.showOpenDialog()
	h.Render()
	browse, err := h.Find("浏览")
	if err != nil {
		t.Fatal(err)
	}
	input, err := h.Find("输入目录")
	if err != nil {
		t.Fatal(err)
	}
	if browse.Height < 50 || input.Y < browse.Y || input.Y+input.Height > browse.Y+browse.Height {
		t.Fatalf("scaled dialog misaligned: input y=%d h=%d, browse y=%d h=%d",
			input.Y, input.Height, browse.Y, browse.Height)
	}
}

func TestInitialDockPanels(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root, Agent: DefaultAgent}, ws, st, state.WorkspaceState{})
	layout := a.dock.Layout()
	if !slices.Equal(layout.Left, []string{treePanelID}) {
		t.Errorf("left dock = %v", layout.Left)
	}
	if len(layout.Bottom) != 0 {
		t.Errorf("bottom dock = %v, want empty", layout.Bottom)
	}
	for _, id := range []string{acpPanelID, termPanelID} {
		if !slices.Contains(layout.Right, id) {
			t.Errorf("right dock = %v, want %s", layout.Right, id)
		}
	}
	for _, id := range []string{previewPanelID, editorPanelID} {
		if !slices.Contains(layout.Center, id) {
			t.Errorf("center dock = %v, want %s", layout.Center, id)
		}
	}
}
