// Package ui is the Forkdesk main UI: a Keel dock with a workspace file
// tree, a preview, a terminal and an ACP conversation panel.
package ui

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dyike/keel/ui/core"
	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/kit"
	"github.com/dyike/keel/ui/theme"
	"github.com/dyike/keel/ui/window"
	"github.com/go-fonts/stix/stix2mathregular"
	"github.com/go-fonts/stix/stix2textitalic"
	"github.com/go-fonts/stix/stix2textregular"

	"forkdesk/internal/cmdline"
	"forkdesk/internal/config"
	"forkdesk/internal/folder"
	"forkdesk/internal/state"
	"forkdesk/internal/workspace"
)

// Config is the CLI-facing configuration for the main window.
type Config struct {
	Version     string
	Workspace   string
	Agent       string
	Shell       string
	TextScale   float32
	BorderColor string
	Servers     []config.Server
	DataDir     string
	Dark        bool
	Smoke       bool
}

//go:embed assets/app_icon.png
var appIconPNG []byte

// DefaultAgent is the ACP server command used when none is configured.
var DefaultAgent = config.DefaultAgentCommand() + " acp"

// uiScale is the configured text scale. Keel's TextScale only changes sp, so
// kit APIs that take plain dp numbers are scaled here as well. Set once before
// any window opens.
var uiScale float32 = 1

func scaledDP(v float32) float32 { return v * uiScale }

// scaledInput is a single-line field whose height follows text_scale. kit.Input
// hardcodes its frame in dp, so the open dialog uses this directly built el.Input.
type scaledInput struct {
	id, placeholder, text string
}

func newScaledInput(id, placeholder string) *scaledInput {
	return &scaledInput{id: id, placeholder: placeholder}
}

func (v *scaledInput) SetValue(s string) { v.text = s }
func (v *scaledInput) Value() string     { return v.text }

func (v *scaledInput) Render(cx *el.Context) el.Element {
	id := v.id + "/text"
	return el.Input().ID(id).Name(v.placeholder).Placeholder(v.placeholder).Bind(&v.text).
		MinH(el.Sp(28)).H(el.Sp(28)).Px(scaledDP(10)).Rounded(theme.RadiusMd).WFull()
}

const (
	treePanelID    = "workspace.tree"
	previewPanelID = "workspace.preview"
	editorPanelID  = "workspace.editor"
	termPanelID    = "workspace.terminal"
	acpPanelID     = "acp.conversation"
)

type panelToggle struct {
	id, label string
	on, off   kit.IconName
	view      *kit.ButtonView
}

type appModel struct {
	cfg      Config
	ws       *workspace.Workspace
	store    *state.Store
	st       state.WorkspaceState
	dock     *kit.DockView
	tree     *fileTree
	preview  *previewPanel
	editor   *editorPanel
	terminal *terminalPanel
	acp      *acpPanel

	saveMu       sync.Mutex
	saveTimer    *time.Timer
	panelToggles []panelToggle
	configButton *kit.ButtonView
	openButton   *kit.ButtonView
	closeButton  *kit.ButtonView
	openDialog   *kit.DialogView
	openPath     *scaledInput
	recent       []string
	openErr      string
	closed       bool
	lastW        float32
	win          *window.Window
}

func placeholder(text string) el.View {
	return el.ViewFunc(func(*el.Context) el.Element {
		return el.Div().Child(el.Text(text))
	})
}

func newApp(cfg Config, ws *workspace.Workspace, st *state.Store, saved state.WorkspaceState) *appModel {
	a := &appModel{cfg: cfg, ws: ws, store: st, st: saved}
	a.tree = newFileTree(ws, func(rel string) {
		a.preview.Open(rel)
		a.scheduleSave()
	}, func(string, bool) { a.scheduleSave() })
	a.terminal = newTerminalPanel(cfg.Shell, cfg.Workspace)
	a.acp = newACPPanel(cfg.Workspace, ws, a.scheduleSave)
	a.editor = newEditorPanel(ws, a.scheduleSave)
	a.preview = newPreviewPanel(ws, a.openEditor)
	if len(saved.PreviewFiles) > 0 {
		for _, rel := range saved.PreviewFiles {
			a.preview.Open(rel)
		}
		a.preview.SetActive(saved.ActivePreview)
	} else if saved.ActiveFile != "" {
		a.preview.Open(saved.ActiveFile)
	}
	a.preview.Start()
	if len(saved.EditorFiles) > 0 {
		for _, rel := range saved.EditorFiles {
			a.editor.Open(rel)
		}
		a.editor.SetActive(saved.ActiveEditor)
	} else if saved.EditorFile != "" {
		a.editor.Open(saved.EditorFile)
	}

	a.dock = kit.Dock(placeholder("面板已关闭，可从右上角按钮重新打开")).
		Panel(kit.DockPanel{ID: treePanelID, Title: "文件", View: a.tree.View()}, kit.DockLeft).
		Panel(kit.DockPanel{ID: previewPanelID, Title: "预览", View: a.preview}, kit.DockCenter).
		Panel(kit.DockPanel{ID: editorPanelID, Title: "编辑", View: a.editor}, kit.DockCenter).
		Panel(kit.DockPanel{ID: acpPanelID, Title: "会话", View: a.acp}, kit.DockRight).
		Panel(kit.DockPanel{ID: termPanelID, Title: "终端", View: a.terminal}, kit.DockRight)
	a.dock.OnLayoutChange(func(kit.DockLayout) { a.scheduleSave() })
	a.dock.Skin(&kit.DockSkin{
		// Remove the scrollbar gutter so tabs fill the 28dp header exactly.
		TabList: func(e *el.DivEl) { e.Pb(0) },
		Header:  func(e *el.DivEl) { e.Bg(theme.Subtle).Py(0).H(el.Sp(28)) },
		Body:    func(e *el.DivEl) { e.P(0) },
		Tab: func(e *el.DivEl, selected bool) {
			// Match the 28dp header and the adjacent buttons exactly.
			e.Py(0).H(el.Sp(28)).Items(el.Center).Justify(el.Center)
			if selected {
				e.Bg(theme.Highlight)
			}
		},
		Separator: func(e *el.DivEl) { e.Bg(theme.Border) },
	})
	for _, t := range []panelToggle{
		{id: treePanelID, label: "文件", on: kit.IconFolder, off: kit.IconFolder},
		{id: previewPanelID, label: "预览", on: kit.IconEye, off: kit.IconEyeOff},
		{id: editorPanelID, label: "编辑", on: kit.IconEdit, off: kit.IconEdit},
		{id: acpPanelID, label: "会话", on: kit.IconUser, off: kit.IconUser},
		{id: termPanelID, label: "终端", on: kit.IconComputer, off: kit.IconComputer},
	} {
		id := t.id
		t.view = kit.Button("", func() { a.togglePanel(id) }).Name(t.label).Variant(kit.ButtonGhost).Size(scaledDP(28))
		a.panelToggles = append(a.panelToggles, t)
	}
	a.configButton = kit.Button("", func() {
		path, err := config.Path()
		if err == nil {
			a.openEditor(path)
		}
	}).Name("配置").Icon(kit.IconSettings).Variant(kit.ButtonGhost).Size(scaledDP(28))
	a.initWorkspaceDialog()
	a.tree.RestoreExpanded(saved.Expanded)
	a.tree.Start()

	restored := false
	if len(saved.Dock) > 0 {
		var layout kit.DockState
		if json.Unmarshal(saved.Dock, &layout) == nil {
			titles := map[string]string{
				treePanelID: "文件", previewPanelID: "预览", editorPanelID: "编辑",
				acpPanelID: "会话", termPanelID: "终端",
			}
			for i := range layout.Panels {
				if title, ok := titles[layout.Panels[i].ID]; ok {
					layout.Panels[i].Title = title
				}
			}
			// Older states have no center preview panel: add it back before
			// restoring, otherwise Restore would drop it.
			for _, id := range []string{previewPanelID, editorPanelID} {
				found := false
				for _, p := range layout.Panels {
					if p.ID == id {
						found = true
					}
				}
				if !found {
					title := "预览"
					if id == editorPanelID {
						title = "编辑器"
					}
					layout.Panels = append(layout.Panels, kit.DockPanelState{ID: id, Title: title})
					layout.Layout.Center = append([]string{id}, layout.Layout.Center...)
					layout.Layout.CenterTree = nil
				}
			}
			if err := a.dock.Restore(layout); err != nil {
				log.Printf("ui: restore dock: %v", err)
			} else {
				restored = true
			}
		}
	}
	// Split() resets split ratios to .5, so never rebuild the default structure
	// after a successful Restore; otherwise saved panel proportions are lost.
	if !restored {
		a.ensureDockStructure()
		a.applyDefaultDockSizes()
	}
	return a
}

// ensureDockStructure arranges the five panels into three columns. It never
// touches sizes, so a restored per-workspace layout stays intact.
func (a *appModel) ensureDockStructure() {
	a.dock.Move(termPanelID, kit.DockRight)
	a.dock.Split(editorPanelID, previewPanelID, kit.DockPlacementBottom)
	a.dock.Split(termPanelID, acpPanelID, kit.DockPlacementBottom)
}

// applyDefaultDockSizes is only for workspaces with no saved layout.
func (a *appModel) applyDefaultDockSizes() {
	l := a.dock.Layout()
	if l.LeftSize <= 0 {
		l.LeftSize = scaledDP(240)
	}
	if l.RightSize <= 0 {
		l.RightSize = scaledDP(360)
	}
	a.dock.SetLayout(l)
}

// openEditor loads a file into the in-app editor and focuses its dock tab.
func (a *appModel) openEditor(rel string) {
	a.editor.Open(rel)
	a.dock.SetVisible(editorPanelID, true)
	a.scheduleSave()
}

// togglePanel shows or hides one dock panel from the header buttons.
func (a *appModel) togglePanel(id string) {
	show := !a.dock.Visible(id)
	a.dock.SetVisible(id, show)
	// Opening the terminal via its toolbar button should let the user type
	// immediately; clicking the tab bar or the text area also focuses it.
	if show && id == termPanelID && a.terminal != nil {
		a.terminal.view.Focus()
	}
	a.scheduleSave()
}

// initWorkspaceDialog builds the open-workspace controls shared by a loaded
// workspace and by the welcome page.
func (a *appModel) initWorkspaceDialog() {
	a.openButton = kit.Button("", a.showOpenDialog).Name("打开工作区").Icon(kit.IconHome).Variant(kit.ButtonGhost).Size(scaledDP(28))
	a.closeButton = kit.Button("", a.closeWorkspace).Name("关闭工作区").Icon(kit.IconClose).Variant(kit.ButtonGhost).Size(scaledDP(28))
	// No label: the field and the browse button both sit in one 28dp row.
	a.openPath = newScaledInput("open-workspace-path", "输入目录，或从下方选择最近工作区")
	if a.store != nil {
		if recent, err := a.store.Recent(); err == nil {
			a.recent = recent
		}
	}
	a.openDialog = kit.Dialog("打开工作区").Body(el.ViewFunc(func(cx *el.Context) el.Element {
		pathRow := el.Div().Row().Gap(scaledDP(8)).Items(el.Center).NoShrink().Child(
			el.Div().Grow().MinW(el.Dp(0)).Child(a.openPath.Render(cx)),
			kit.Button("浏览", a.browseWorkspace).Name("浏览工作区目录").Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
		)
		col := el.Div().Gap(scaledDP(8)).Child(pathRow)
		if a.openErr != "" {
			col.Child(el.Text("错误：" + a.openErr).TextColor(theme.DangerText))
		}
		if len(a.recent) > 0 {
			col.Child(el.Text("最近工作区").TextSize(theme.TextXs).TextColor(theme.Muted))
			for _, dir := range a.recent {
				d := dir
				col.Child(kit.Button(d, func() { a.openPath.SetValue(d) }).Variant(kit.ButtonGhost).Size(scaledDP(28)).Render(cx))
			}
		}
		return col
	})).Footer(
		kit.Button("取消", func() { a.openDialog.SetValue(false) }).Variant(kit.ButtonSecondary).Size(scaledDP(28)),
		kit.Button("打开", a.confirmOpenWorkspace).Variant(kit.ButtonPrimary).Size(scaledDP(28)),
	)
}

// newWelcomeApp is a window with no workspace: only the toolbar and welcome
// body render. The first launch uses it instead of opening the current dir.
func newWelcomeApp(cfg Config, st *state.Store) *appModel {
	a := &appModel{cfg: cfg, store: st, closed: true}
	a.initWorkspaceDialog()
	return a
}

func (a *appModel) showOpenDialog() {
	a.openErr = ""
	a.openPath.SetValue(a.cfg.Workspace)
	a.openDialog.SetValue(true)
}

// browseWorkspace asks the platform for a directory. The native picker blocks
// its own goroutine, so the dialog stays responsive while the user chooses.
func (a *appModel) browseWorkspace() {
	go func() {
		dir, err := folder.Pick("选择工作区目录")
		if err != nil {
			core.Update(func() { a.openErr = err.Error() })
			return
		}
		if dir == "" {
			return
		}
		core.Update(func() {
			a.openErr = ""
			a.openPath.SetValue(dir)
		})
	}()
}

func (a *appModel) confirmOpenWorkspace() {
	dir := strings.TrimSpace(a.openPath.Value())
	if dir == "" {
		return
	}
	abs, err := filepath.Abs(dir)
	if err == nil {
		var info os.FileInfo
		info, err = os.Stat(abs)
		if err == nil && !info.IsDir() {
			err = fmt.Errorf("%q is not a directory", abs)
		}
	}
	if err != nil {
		a.openErr = err.Error()
		return
	}
	a.openDialog.SetValue(false)
	a.switchWorkspace(abs)
}

func windowTitle(cfg Config) string {
	title := "Forkdesk"
	if cfg.Version != "" {
		title += " " + cfg.Version
	}
	return title
}

// switchWorkspace opens a new window for another workspace and closes this
// one. A fresh app model avoids stale panels, watchers and agent sessions.
func (a *appModel) switchWorkspace(dir string) {
	cfg := a.cfg
	cfg.Workspace = dir
	next, err := openWorkspace(cfg)
	if err != nil {
		a.openErr = err.Error()
		a.openDialog.SetValue(true)
		return
	}
	next.win = window.Open(window.Options{
		Title:     windowTitle(cfg),
		Width:     1280,
		Height:    800,
		TextScale: cfg.TextScale,
		Content:   el.Root(next),
		OnClose:   next.stop,
	})
	a.saveNow()
	a.stop()
	if a.win != nil {
		a.win.Close()
	}
}

// closeWorkspace returns to the welcome page and releases workspace resources.
func (a *appModel) closeWorkspace() {
	a.saveNow()
	a.stop()
	a.closed = true
}

func (a *appModel) stop() {
	if a.tree != nil && a.tree.watcher != nil {
		a.tree.watcher.Close()
	}
	if a.preview != nil && a.preview.watcher != nil {
		a.preview.watcher.Close()
	}
	if a.terminal != nil {
		a.terminal.Stop()
	}
	if a.acp != nil {
		if a.acp.cancel != nil {
			a.acp.cancel()
		}
		if a.acp.client != nil {
			a.acp.client.Close()
			a.acp.client = nil
		}
	}
}

func (a *appModel) welcomeView(cx *el.Context) el.Element {
	return el.Div().Flex(1).MinH(el.Dp(0)).Items(el.Center).Justify(el.Center).Child(
		el.Div().Gap(scaledDP(12)).Items(el.Center).Child(
			el.Text("Forkdesk"),
			el.Text("当前没有打开的工作区").TextColor(theme.Muted),
			kit.Button("打开工作区", a.showOpenDialog).Variant(kit.ButtonPrimary).Size(scaledDP(28)).Render(cx),
		),
	)
}

// Render implements el.View for the window root.
func (a *appModel) Render(cx *el.Context) el.Element {
	w, _ := cx.ViewportSize()
	if !a.closed {
		// Keep the center/right width ratio when the window is resized. The left
		// panel size is fixed; only the remaining space is redistributed.
		if w > 0 && a.lastW > 0 && (w > a.lastW+1 || w < a.lastW-1) {
			l := a.dock.Layout()
			oldAvail, newAvail := a.lastW-l.LeftSize, w-l.LeftSize
			minSide := scaledDP(160)
			if oldAvail > minSide && newAvail > minSide {
				right := l.RightSize * newAvail / oldAvail
				l.RightSize = max(minSide, min(right, newAvail-minSide))
				a.dock.SetLayout(l)
			}
		}
		if w > 0 {
			a.lastW = w
		}
		_, vh := cx.ViewportSize()
		l := a.dock.Layout()
		a.preview.SetViewport(w-l.LeftSize-l.RightSize-scaledDP(24), vh-scaledDP(56))
	}
	workspaceLabel := a.cfg.Workspace
	if a.closed {
		workspaceLabel = "未打开工作区"
	}
	header := el.Div().Row().Gap(scaledDP(8)).Items(el.Center).NoShrink().Child(
		a.openButton.Render(cx),
		a.closeButton.Render(cx),
		el.Text("工作区："+workspaceLabel).Grow(),
	)
	if !a.closed {
		// The config file belongs to an open workspace; the welcome page has
		// nothing to configure yet.
		header.Child(a.configButton.Render(cx))
		for i := range a.panelToggles {
			t := &a.panelToggles[i]
			shown := a.dock.Visible(t.id)
			icon := t.off
			if shown {
				icon = t.on
			}
			t.view.Icon(icon)
			t.view.SetSelected(shown)
			header.Child(t.view.Render(cx))
		}
	}
	body := el.Div().Flex(1).MinH(el.Dp(0))
	if a.closed {
		body.Child(a.welcomeView(cx))
	} else {
		body.Child(a.dock.Render(cx))
	}
	return el.Div().Child(header, body, a.openDialog.Render(cx))
}

// scheduleSave debounces persistence; it must be called under the frame lock.
func (a *appModel) scheduleSave() {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	if a.saveTimer != nil {
		a.saveTimer.Reset(300 * time.Millisecond)
		return
	}
	a.saveTimer = time.AfterFunc(300*time.Millisecond, func() {
		core.Update(a.saveNow)
	})
}

func (a *appModel) saveNow() {
	// The welcome page has no dock or workspace state to persist.
	if a.closed || a.cfg.Workspace == "" || a.dock == nil || a.store == nil {
		return
	}
	snapshot, err := a.dock.Snapshot()
	if err != nil {
		log.Printf("ui: dock snapshot: %v", err)
		return
	}
	dock, err := json.Marshal(snapshot)
	if err != nil {
		log.Printf("ui: marshal dock: %v", err)
		return
	}
	a.st.Dock = dock
	a.st.Expanded = a.tree.Expanded()
	a.st.ActiveFile = a.preview.Path()
	a.st.EditorFile = a.editor.Path()
	a.st.PreviewFiles = a.preview.Paths()
	a.st.EditorFiles = a.editor.Paths()
	a.st.ActivePreview = a.preview.ActiveIndex()
	a.st.ActiveEditor = a.editor.ActiveIndex()
	a.st.Shell = a.terminal.shell
	a.st.Transcript = a.acp.Transcript()
	a.st.Sessions = a.acp.Sessions()
	a.st.ACPConfig = a.acp.Config()
	a.st.ACPTabs = a.acp.TabsState()
	a.st.ActiveTab = a.acp.ActiveTab()
	a.st.ActiveAgent = a.acp.ActiveAgentID()
	a.st.Agents = a.acp.Agents()
	if err := a.store.Save(a.cfg.Workspace, a.st); err != nil {
		log.Printf("ui: save state: %v", err)
	}
}

// prepareAgents builds the agent list from config.json. A CLI -agent override
// only selects or adds one server; it must never hide the configured servers.
func prepareAgents(servers []config.Server, override string, fallback []state.AgentConfig) ([]state.AgentConfig, string) {
	agents := config.ToAgents(servers)
	active := ""
	if override != "" {
		if parts := cmdline.Split(override); len(parts) > 0 {
			name := parts[0]
			base := filepath.Base(name)
			for i := range agents {
				if strings.EqualFold(agents[i].ID, name) || strings.EqualFold(filepath.Base(agents[i].ID), base) {
					agents[i].Command = override
					agents[i].ID = name
					active = name
					break
				}
			}
			if active == "" {
				agents = append(agents, state.AgentConfig{ID: name, Name: name, Command: override})
				active = name
			}
		}
	}
	if len(agents) == 0 {
		agents = fallback
	}
	if active == "" && len(agents) > 0 {
		active = agents[0].ID
	}
	return agents, active
}

// openWorkspace builds a fresh app model for one workspace directory. It is
// also used when the user switches workspaces from the toolbar.
func openWorkspace(cfg Config) (*appModel, error) {
	abs, err := filepath.Abs(cfg.Workspace)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("workspace %q: %w", abs, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace %q is not a directory", abs)
	}
	cfg.Workspace = abs
	ws, err := workspace.Open(cfg.Workspace)
	if err != nil {
		return nil, err
	}
	st, err := state.Open(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	saved, err := st.Load(cfg.Workspace)
	if err != nil {
		return nil, err
	}
	if cfg.Agent == "" {
		cfg.Agent = saved.ActiveAgent
	}
	if cfg.Agent == "" {
		cfg.Agent = DefaultAgent
	}
	if cfg.Shell == "" {
		cfg.Shell = saved.Shell
	}
	if cfg.Shell == "" {
		cfg.Shell = config.DefaultShell()
	}
	if cfg.TextScale <= 0 {
		cfg.TextScale = 1
	}
	agents, activeAgent := prepareAgents(cfg.Servers, cfg.Agent, saved.Agents)
	saved.ActiveAgent, saved.Shell = activeAgent, cfg.Shell
	a := newApp(cfg, ws, st, saved)
	a.terminal.Start()
	a.acp.Connect(agents, activeAgent, saved.Sessions, saved.ACPConfig, saved.ACPTabs, saved.ActiveTab, saved.Transcript)
	return a, nil
}

// startupWorkspace returns only an explicit -workspace. Recent workspaces are
// offered in the open dialog, never restored automatically at startup.
func startupWorkspace(cfg Config) string { return cfg.Workspace }

// Run opens the main window and enters the Keel event loop.
func Run(cfg Config) error {
	if cfg.TextScale <= 0 {
		cfg.TextScale = 1
	}
	uiScale = cfg.TextScale
	st, err := state.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	cfg.Workspace = startupWorkspace(cfg)
	palette := theme.Light()
	if cfg.Dark {
		palette = theme.Dark()
	}
	if border, err := config.ParseColor(cfg.BorderColor); err == nil {
		palette.Border, palette.Outline = border, border
	}
	theme.Apply(palette)
	if err := theme.LoadFonts(stix2mathregular.TTF, stix2textitalic.TTF, stix2textregular.TTF); err != nil {
		return err
	}
	if err := window.SetIcon(appIconPNG); err != nil {
		log.Printf("ui: set icon: %v", err)
	}

	var a *appModel
	if cfg.Workspace == "" {
		a = newWelcomeApp(cfg, st)
	} else {
		a, err = openWorkspace(cfg)
		if err != nil {
			return err
		}
	}
	// window.Main returns when the last window closes. Release the ConPTY
	// session and agent there too: without this the helper and shell survive
	// as orphan processes after the GUI is gone. stop() is idempotent.
	defer a.stop()
	if cfg.Smoke {
		time.AfterFunc(3*time.Second, func() { os.Exit(0) })
	}

	a.win = window.Open(window.Options{
		Title:     windowTitle(cfg),
		Width:     1280,
		Height:    800,
		TextScale: cfg.TextScale,
		Content:   el.Root(a),
		// Closing the window must release the ConPTY session immediately;
		// window.Main() may not return on every platform.
		OnClose: a.stop,
	})
	window.Main()
	return nil
}

// UpdateFromBackground is the single entry point for goroutines that need to
// change UI state: Keel requires all view access to happen under the frame lock.
func UpdateFromBackground(fn func()) { core.Update(fn) }
