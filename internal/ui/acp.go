package ui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dyike/keel/gio/io/key"
	"github.com/dyike/keel/ui/core"
	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/kit"
	"github.com/dyike/keel/ui/markdown"
	"github.com/dyike/keel/ui/theme"

	"forkdesk/internal/acp"
	"forkdesk/internal/cmdline"
	"forkdesk/internal/conversation"
	"forkdesk/internal/state"
	"forkdesk/internal/version"
	"forkdesk/internal/workspace"
)

// acpHost confines the agent's file tools to the workspace root.
type acpHost struct{ ws *workspace.Workspace }

// full resolves symlinks before applying the workspace boundary. Without it
// an agent could create or follow a symlink inside the workspace to reach
// files outside it, bypassing Workspace.Full's lexical check.
func (h acpHost) full(path string) (string, error) {
	full, err := h.ws.Full(path)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(h.ws.Root)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		// A new file does not exist yet: resolve its parent instead.
		real, err = filepath.EvalSymlinks(filepath.Dir(full))
		if err != nil {
			return "", err
		}
		real = filepath.Join(real, filepath.Base(full))
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path outside workspace: %q", path)
	}
	return full, nil
}

func (h acpHost) ReadText(path string, line, limit *uint32) (string, error) {
	full, err := h.full(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open(full)
	if err != nil {
		return "", err
	}
	defer f.Close()
	start := 1
	if line != nil && *line > 0 {
		start = int(*line)
	}
	// Scan only the requested range instead of splitting an entire (possibly
	// very large) file into lines. A 1 MiB per-line cap still accommodates
	// minified sources while preventing an unbounded allocation.
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	var b strings.Builder
	const maxRead = 8 << 20
	n := 0
	for scanner.Scan() {
		n++
		if n < start {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(strings.TrimSuffix(scanner.Text(), "\r"))
		if b.Len() > maxRead {
			return "", fmt.Errorf("line range too large")
		}
		if limit != nil && *limit > 0 && n-start+1 >= int(*limit) {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if n < start {
		return "", fmt.Errorf("line %d out of range", start)
	}
	return b.String(), nil
}

func (h acpHost) WriteText(path, content string) error {
	full, err := h.full(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(full), ".acp-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, 0o644); err != nil {
		return err
	}
	return os.Rename(name, full)
}

type acpViewMessage struct {
	id     string
	role   conversation.Role
	text   string
	tool   string
	status string
	doc    *markdown.Doc
}

type approval struct {
	req   acp.PermissionRequest
	reply chan string
}

type elicitationField struct {
	name       string
	title      string
	input      *kit.InputView
	selectView *kit.SelectView
}

type elicitationState struct {
	req    acp.ElicitationRequest
	reply  chan acp.ElicitationResult
	fields []elicitationField
}

// acpTabSnapshot keeps the state of an inactive conversation tab.
type acpTabSnapshot struct {
	id          string
	title       string
	titleLocked bool // user renamed it: never overwrite from conversation text
	titleView   *acpTabTitleView
	conv        *conversation.Conversation
	views       []*acpViewMessage
	scroller    *kit.MessageScrollerView
	prompt      string
	busy        bool
	sessions    map[string]string
}

// acpTabTitleView is the display-only content of a tab header. Double-click
// opens a floating rename editor; submitting locks the title.
type acpTabTitleView struct {
	p  *acpPanel
	id string
}

func newTabTitleView(p *acpPanel, id string) *acpTabTitleView {
	return &acpTabTitleView{p: p, id: id}
}

// renameState is the floating editor for one tab. It lives in an overlay so
// the field is not clipped by the 28dp tab strip and keeps focus while typing.
type renameState struct {
	id    string
	input *kit.InputView
}

func (v *acpTabTitleView) startEdit() {
	snap := v.p.snapshots[v.id]
	if snap == nil || v.p.renaming != nil {
		return
	}
	input := kit.Input("会话名称").MaxLength(80)
	input.SetValue(snap.title)
	input.OnSubmit(func(text string) { v.p.commitRename(v.id, text) })
	v.p.renaming = &renameState{id: v.id, input: input}
}

func (p *acpPanel) commitRename(id, text string) {
	p.renaming = nil
	text = strings.TrimSpace(text)
	snap := p.snapshots[id]
	if snap == nil || text == "" {
		return
	}
	snap.title = text
	snap.titleLocked = true
	p.rebuildTabs()
	p.changed()
}

func (p *acpPanel) cancelRename(id string) {
	if p.renaming != nil && p.renaming.id == id {
		p.renaming = nil
	}
}

func (v *acpTabTitleView) Render(cx *el.Context) el.Element {
	title := v.id
	if snap := v.p.snapshots[v.id]; snap != nil {
		title = snap.title
	}
	return el.Div().ID("acp-tab-title-" + v.id).OnDoubleClick(v.startEdit).
		Child(el.Text(title).Grow().MinW(el.Dp(0)).MaxLines(1))
}

// acpPanel is the right-hand conversation panel.
type acpPanel struct {
	cwd      string
	ws       *workspace.Workspace
	onChange func()

	agents        []state.AgentConfig
	active        int
	sessionIDs    map[string]string
	configPrefs   map[string]string
	config        []acp.ConfigOption
	conv          *conversation.Conversation
	views         []*acpViewMessage
	scroller      *kit.MessageScrollerView
	prompt        string
	serverSelect  *kit.SelectView
	modeSelect    *kit.SelectView
	modelSelect   *kit.SelectView
	thoughtSelect *kit.SelectView
	sendButton    *kit.ButtonView
	stopButton    *kit.ButtonView
	usedTokens    uint64
	windowTokens  uint64

	tabs      *kit.TabsView
	snapshots map[string]*acpTabSnapshot
	tabOrder  []string
	activeTab string
	tabSeq    int

	client      *acp.Client
	sessionID   string
	busy        bool
	status      string
	ctx         context.Context
	cancel      context.CancelFunc
	approval    *approval
	elicitation *elicitationState
	renaming    *renameState
	configGen   uint64
	serverGen   uint64 // guards asynchronous agent connects against stale callbacks
	mu          sync.Mutex
}

// isCurrentServer reports whether a background connect still belongs to the
// active agent. It is read under mu from goroutines; UI writes happen under
// the frame lock, so no callback from a replaced agent can touch live views.
func (p *acpPanel) isCurrentServer(gen uint64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.serverGen == gen
}

func newACPPanel(cwd string, ws *workspace.Workspace, onChange func()) *acpPanel {
	p := &acpPanel{
		cwd: cwd, ws: ws, onChange: onChange, sessionIDs: map[string]string{},
		configPrefs: map[string]string{}, status: "未连接",
		snapshots: map[string]*acpTabSnapshot{},
	}
	p.conv = conversation.Parse(nil)
	p.scroller = kit.MessageScroller(nil, scaledDP(160), p.item)
	p.syncKeys()
	p.tabs = kit.Tabs().
		Closable(func(i int) { core.Update(func() { p.closeTab(i) }) }).
		OnChange(func(i int) { p.selectTab(i) })

	p.serverSelect = kit.Select("").Hint("Agent").Size(scaledDP(28)).OnChange(func(id string) {
		for i, a := range p.agents {
			if a.ID == id {
				p.useServer(i)
				return
			}
		}
	})
	p.modeSelect = kit.Select("").Hint("mode").Size(scaledDP(28)).OnChange(func(v string) { p.setConfigByCategory("mode", v) })
	p.modelSelect = kit.Select("").Hint("model").Size(scaledDP(28)).Searchable().OnChange(func(v string) { p.setConfigByCategory("model", v) })
	p.thoughtSelect = kit.Select("").Hint("effort").Size(scaledDP(28)).OnChange(func(v string) { p.setConfigByCategory("thought_level", v) })
	p.sendButton = kit.Button("", func() { p.Send(p.prompt) }).Name("发送").Icon(kit.IconArrowUp).Variant(kit.ButtonPrimary).Size(scaledDP(28)).Width(scaledDP(48))
	p.stopButton = kit.Button("", p.Cancel).Name("停止").Icon(kit.IconStop).Variant(kit.ButtonDanger).Size(scaledDP(28)).Width(scaledDP(48))
	return p
}

// Connect starts the configured agent and recreates or resumes its session.
func (p *acpPanel) Connect(agents []state.AgentConfig, activeID string, sessions map[string]string, cfg map[string]string, savedTabs []state.ACPTabState, activeTab string, transcript json.RawMessage) {
	if len(agents) == 0 {
		if activeID == "" {
			activeID = DefaultAgent
		}
		agents = []state.AgentConfig{{ID: activeID, Name: activeID, Command: activeID}}
	}
	if sessions != nil {
		p.sessionIDs = sessions
	}
	if cfg != nil {
		p.configPrefs = cfg
	}
	p.agents = agents
	p.active = 0
	for i, a := range agents {
		if a.ID == activeID {
			p.active = i
			break
		}
	}
	// Rebuild all tabs from saved state, or start with the legacy transcript.
	p.snapshots = map[string]*acpTabSnapshot{}
	p.tabOrder = nil
	if len(savedTabs) > 0 {
		for _, saved := range savedTabs {
			// Keep the ID counter ahead of restored tabs so new IDs never
			// collide with them (see newTabID).
			if n := tabIDNumber(saved.ID); n > p.tabSeq {
				p.tabSeq = n
			}
			conv := conversation.Parse(saved.Transcript)
			p.views = nil
			for _, m := range conv.Messages {
				p.addView(m)
			}
			views := p.views
			snap := &acpTabSnapshot{
				id: saved.ID, title: saved.Title, titleLocked: saved.TitleLocked,
				conv: conv, views: views,
				scroller: kit.MessageScroller(nil, scaledDP(160), p.item), sessions: saved.Sessions,
			}
			snap.titleView = newTabTitleView(p, snap.id)
			if snap.title == "" {
				snap.title = titleFromConv(conv)
			}
			if snap.sessions == nil {
				snap.sessions = map[string]string{}
			}
			p.snapshots[snap.id] = snap
			p.tabOrder = append(p.tabOrder, snap.id)
		}
		if activeTab == "" || p.snapshots[activeTab] == nil {
			activeTab = p.tabOrder[len(p.tabOrder)-1]
		}
	} else {
		conv := conversation.Parse(transcript)
		p.views = nil
		for _, m := range conv.Messages {
			p.addView(m)
		}
		snap := &acpTabSnapshot{
			id: p.newTabID(), title: titleFromConv(conv), conv: conv, views: p.views,
			scroller: kit.MessageScroller(nil, scaledDP(160), p.item), sessions: map[string]string{},
		}
		snap.titleView = newTabTitleView(p, snap.id)
		p.snapshots[snap.id] = snap
		p.tabOrder = append(p.tabOrder, snap.id)
		activeTab = snap.id
	}
	p.rebuildTabs()
	p.loadTab(activeTab)
	// No agent process is started at launch. Selecting one in the Agent
	// dropdown below the input starts the ACP server on demand.
	p.status = "未连接（请在下方选择 Agent）"
	p.applyConfigOptions(nil)
}

func (p *acpPanel) newTabID() string {
	// Skip IDs already used by restored tabs; a fresh panel starts tabSeq at
	// zero, but restored tabs keep IDs like "tab-1" (see Connect), so without
	// this guard a new tab would overwrite an existing snapshot and `tabOrder`
	// would hold duplicate IDs — every tab then shares one conversation.
	for {
		p.tabSeq++
		id := fmt.Sprintf("tab-%d", p.tabSeq)
		if p.snapshots[id] == nil {
			return id
		}
	}
}

// tabIDNumber returns the numeric suffix of a "tab-N" ID, or 0 for any other
// format. Restored tabs use their saved IDs verbatim, so the counter must be
// advanced past them before creating new tabs.
func tabIDNumber(id string) int {
	if !strings.HasPrefix(id, "tab-") {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimPrefix(id, "tab-"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func titleFromConv(c *conversation.Conversation) string {
	for _, m := range c.Messages {
		if m.Role == conversation.User && m.Text != "" {
			r := []rune(m.Text)
			if len(r) > 12 {
				return string(r[:12]) + "…"
			}
			return string(r)
		}
	}
	return "新会话"
}

func (p *acpPanel) rebuildTabs() {
	tabs := kit.Tabs().Height(scaledDP(28))
	for _, id := range p.tabOrder {
		if snap := p.snapshots[id]; snap != nil {
			tabs.AddItem(kit.TabItem{Title: snap.title, Content: snap.titleView})
		}
	}
	tabs.Closable(func(i int) { core.Update(func() { p.closeTab(i) }) })
	tabs.OnChange(func(i int) { p.selectTab(i) })
	for i, id := range p.tabOrder {
		if id == p.activeTab {
			tabs.SetValue(i)
			break
		}
	}
	p.tabs = tabs
}

func (p *acpPanel) snapshotCurrent() {
	if p.activeTab == "" {
		return
	}
	snap := p.snapshots[p.activeTab]
	if snap == nil {
		return
	}
	snap.conv, snap.views, snap.scroller = p.conv, p.views, p.scroller
	snap.prompt, snap.busy = p.prompt, p.busy
	if snap.sessions == nil {
		snap.sessions = map[string]string{}
	}
	if id := p.agentID(); id != "" && p.sessionID != "" {
		snap.sessions[id] = p.sessionID
	}
	if !snap.titleLocked {
		snap.title = titleFromConv(snap.conv)
	}
}

func (p *acpPanel) loadTab(id string) {
	snap := p.snapshots[id]
	if snap == nil {
		return
	}
	p.activeTab = id
	p.conv, p.views, p.scroller = snap.conv, snap.views, snap.scroller
	p.prompt, p.busy = snap.prompt, snap.busy
	p.sessionID = snap.sessions[p.agentID()]
	p.syncKeys()
	// rebuildTabs creates a fresh TabsView that starts at index 0; keep the
	// visible selection in sync with the tab we just loaded.
	for i, id := range p.tabOrder {
		if id == p.activeTab {
			p.tabs.SetValue(i)
			break
		}
	}
}

func (p *acpPanel) agentID() string {
	if p.active < len(p.agents) {
		return p.agents[p.active].ID
	}
	return ""
}

func (p *acpPanel) selectTab(i int) {
	if i < 0 || i >= len(p.tabOrder) {
		return
	}
	id := p.tabOrder[i]
	if id == p.activeTab {
		return
	}
	p.snapshotCurrent()
	p.loadTab(id)
	if p.client != nil && p.sessionID == "" {
		p.ensureSession()
	}
	p.changed()
}

func (p *acpPanel) newTab() {
	// A second click before the current tab has any content should not create
	// a duplicate empty tab. Check the live conversation (the snapshot can be
	// stale), and select by tab index — p.active is the *agent* index.
	if p.conv == nil || len(p.conv.Messages) == 0 {
		for i, id := range p.tabOrder {
			if id == p.activeTab {
				p.tabs.SetValue(i)
				break
			}
		}
		return
	}
	p.snapshotCurrent()
	id := p.newTabID()
	conv := conversation.Parse(nil)
	snap := &acpTabSnapshot{
		id: id, title: titleFromConv(conv), conv: conv,
		views: nil, scroller: kit.MessageScroller(nil, scaledDP(160), p.item),
		sessions: map[string]string{},
	}
	snap.titleView = newTabTitleView(p, id)
	p.snapshots[id] = snap
	p.tabOrder = append(p.tabOrder, id)
	p.rebuildTabs()
	p.loadTab(id)
	if p.client != nil {
		p.ensureSession()
	}
	p.changed()
}

func (p *acpPanel) closeTab(i int) {
	if i < 0 || i >= len(p.tabOrder) {
		return
	}
	if len(p.tabOrder) == 1 {
		p.clearContext()
		return
	}
	id := p.tabOrder[i]
	p.snapshotCurrent()
	delete(p.snapshots, id)
	p.tabOrder = append(p.tabOrder[:i], p.tabOrder[i+1:]...)
	next := i
	if next >= len(p.tabOrder) {
		next = len(p.tabOrder) - 1
	}
	p.rebuildTabs()
	p.loadTab(p.tabOrder[next])
	p.changed()
}

// clearContext drops the current conversation and opens a fresh ACP session.
func (p *acpPanel) clearContext() {
	p.conv = conversation.Parse(nil)
	p.views = nil
	p.sessionID = ""
	p.busy = false
	p.syncKeys()
	if snap := p.snapshots[p.activeTab]; snap != nil {
		delete(snap.sessions, p.agentID())
	}
	p.snapshotCurrent()
	if p.client != nil {
		p.ensureSession()
	}
	p.changed()
}

func (p *acpPanel) ensureSession() {
	if p.client == nil || p.sessionID != "" {
		return
	}
	client, ctx, agentID := p.client, p.ctx, p.agentID()
	go func() {
		res, err := client.NewSession(ctx, p.cwd)
		go core.Update(func() {
			if p.client != client || p.sessionID != "" {
				return
			}
			if err != nil {
				p.appendSystem("新建会话失败：" + err.Error())
				return
			}
			p.sessionID = res.SessionID
			if snap := p.snapshots[p.activeTab]; snap != nil {
				if snap.sessions == nil {
					snap.sessions = map[string]string{}
				}
				snap.sessions[agentID] = res.SessionID
			}
			p.applyConfigOptions(res.ConfigOptions)
			p.applyPreferences(res.ConfigOptions)
			p.changed()
		})
	}()
}

func (p *acpPanel) addView(m conversation.Message) *acpViewMessage {
	v := &acpViewMessage{id: m.ID, role: m.Role, text: m.Text, tool: m.Tool, status: m.Status}
	if m.Role == conversation.Agent {
		v.doc = markdown.New(m.Text).NoCache()
	}
	p.views = append(p.views, v)
	return v
}

func (p *acpPanel) syncKeys() {
	keys := make([]string, len(p.views))
	for i, v := range p.views {
		// Keys must stay stable while a message streams: changing a key makes
		// the virtual list drop its measured height and rebuild the row, which
		// shows up as a flicker during fast replies.
		keys[i] = "acp-" + v.id
	}
	p.scroller.SetKeys(keys)
}

func (p *acpPanel) item(cx *el.Context, i int) el.Element {
	v := p.views[i]
	switch v.role {
	case conversation.User:
		return kit.Message("我", el.ViewFunc(func(*el.Context) el.Element { return el.Text(v.text) })).User().Render(cx)
	case conversation.Tool:
		text := v.tool
		if v.status != "" {
			text += " — " + v.status
		}
		return kit.Message("工具", el.ViewFunc(func(*el.Context) el.Element { return el.Text(text) })).Render(cx)
	case conversation.System:
		return kit.Message("系统", el.ViewFunc(func(*el.Context) el.Element { return el.Text(v.text) })).Render(cx)
	default:
		if v.doc == nil {
			v.doc = markdown.New(v.text).NoCache()
		}
		return kit.Message("Agent", v.doc).Render(cx)
	}
}

func (p *acpPanel) appendSystem(text string) {
	m := p.conv.Add(conversation.System, text)
	p.addView(*m)
	p.syncKeys()
	p.scroller.ScrollToEnd()
	p.changed()
}

func (p *acpPanel) changed() {
	if snap := p.snapshots[p.activeTab]; snap != nil && !snap.titleLocked {
		if title := titleFromConv(snap.conv); title != snap.title {
			snap.title = title
			for i, id := range p.tabOrder {
				if id == p.activeTab {
					p.tabs.SetItem(i, kit.TabItem{Title: title, Content: snap.titleView})
					break
				}
			}
		}
	}
	if p.onChange != nil {
		p.onChange()
	}
}

// configIDFor resolves a protocol config option by its category.
func (p *acpPanel) configIDFor(category string) string {
	for _, o := range p.config {
		if o.Category == category {
			return o.ID
		}
	}
	return ""
}

// configOptionLabel renders one selectable value. Some agents put per-model
// credit cost in Description (e.g. "x0.29 credits"); show it next to the model
// name so the user can compare models without leaving the dropdown.
func configOptionLabel(category string, v acp.ConfigOptionValue) string {
	label := v.Name
	if label == "" {
		label = v.Value
	}
	if category == "model" && v.Description != "" {
		label += " (" + v.Description + ")"
	}
	return label
}

// applyConfigOptions refreshes the selects from agent-provided configOptions.
func (p *acpPanel) applyConfigOptions(options []acp.ConfigOption) {
	p.config = options
	entries := make([]kit.SelectOption, 0, len(p.agents))
	for _, a := range p.agents {
		entries = append(entries, kit.SelectOption{Value: a.ID, Label: a.Name})
	}
	p.serverSelect.SetEntries(entries...)
	p.serverSelect.SetValue(p.ActiveAgentID())
	if p.client == nil {
		p.serverSelect.SetValue("")
	}

	for _, target := range []struct {
		category string
		view     *kit.SelectView
	}{
		{"mode", p.modeSelect}, {"model", p.modelSelect}, {"thought_level", p.thoughtSelect},
	} {
		id := p.configIDFor(target.category)
		if id == "" {
			target.view.SetEntries()
			target.view.SetValue("")
			continue
		}
		var opts []kit.SelectOption
		for _, o := range p.config {
			if o.ID != id {
				continue
			}
			for _, v := range o.Options {
				opts = append(opts, kit.SelectOption{Value: v.Value, Label: configOptionLabel(target.category, v)})
			}
		}
		target.view.SetEntries(opts...)
		value := target.view.Value()
		if pref := p.configPrefs[id]; pref != "" {
			value = pref
		} else if current := p.optionValue(id); current != "" {
			value = current
		}
		offered := false
		for _, o := range opts {
			if o.Value == value {
				offered = true
				break
			}
		}
		if !offered {
			value = ""
		}
		target.view.SetValue(value)
	}
}

func (p *acpPanel) optionValue(id string) string {
	for _, o := range p.config {
		if o.ID == id {
			return o.CurrentValue
		}
	}
	return ""
}

// setConfigByCategory sends session/set_config_option to the active agent.
func (p *acpPanel) setConfigByCategory(category, value string) {
	id := p.configIDFor(category)
	if id == "" || value == "" || p.client == nil || p.sessionID == "" {
		return
	}
	p.configPrefs[id] = value
	p.configGen++
	p.changed()
	client, ctx, gen := p.client, p.ctx, p.configGen
	go func() {
		res, err := client.SetConfigOption(ctx, p.sessionID, id, value)
		go core.Update(func() {
			if p.client != client || p.configGen != gen {
				return
			}
			if err != nil {
				p.appendSystem("配置失败：" + err.Error())
				return
			}
			p.status = "已切换：" + value
			if len(res.ConfigOptions) > 0 {
				p.applyConfigOptions(res.ConfigOptions)
			} else {
				for i := range p.config {
					if p.config[i].ID == id {
						p.config[i].CurrentValue = value
					}
				}
				p.applyConfigOptions(p.config)
			}
		})
	}()
}

// applyPreferences re-applies saved config choices to a resumed or new session.
func (p *acpPanel) applyPreferences(options []acp.ConfigOption) {
	client, ctx, gen := p.client, p.ctx, p.configGen
	if client == nil {
		return
	}
	type choice struct{ id, value string }
	var queue []choice
	for id, value := range p.configPrefs {
		if value == "" {
			continue
		}
		for _, o := range options {
			if o.ID != id {
				continue
			}
			for _, v := range o.Options {
				if v.Value == value {
					queue = append(queue, choice{id, value})
				}
			}
		}
	}
	go func() {
		current := options
		for _, c := range queue {
			res, err := client.SetConfigOption(ctx, p.sessionID, c.id, c.value)
			if err != nil || p.configGen != gen || p.client != client {
				return
			}
			if len(res.ConfigOptions) > 0 {
				current = res.ConfigOptions
			} else {
				for i := range current {
					if current[i].ID == c.id {
						current[i].CurrentValue = c.value
					}
				}
			}
			go core.Update(func() { p.applyConfigOptions(current) })
		}
	}()
}

// connectTimeout bounds each blocking ACP handshake/session RPC. Without it a
// hung agent would keep the UI in "connecting" state forever.
const connectTimeout = 20 * time.Second

func (p *acpPanel) useServer(index int) {
	p.snapshotCurrent()
	p.configGen++
	p.mu.Lock()
	p.serverGen++
	gen := p.serverGen
	p.mu.Unlock()
	if p.cancel != nil {
		p.cancel()
	}
	if p.client != nil {
		p.client.Close()
		p.client = nil
	}
	// A prompt in flight on the old client returns early from its completion
	// callback once p.client changes, so it can never clear busy itself. Reset
	// all per-agent state here or the UI stays stuck on "stop" after a switch.
	p.busy = false
	p.sessionID = ""
	p.usedTokens, p.windowTokens = 0, 0
	p.mu.Lock()
	p.approval = nil
	p.elicitation = nil
	p.mu.Unlock()
	p.renaming = nil
	if len(p.agents) == 0 {
		p.status = "未连接"
		p.changed()
		return
	}
	p.active = index
	agent := p.agents[index]
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	command := agent.Command
	if len(agent.Args) > 0 && !strings.ContainsAny(command, " \t") {
		parts := []string{command}
		parts = append(parts, agent.Args...)
		for i := range parts {
			parts[i] = cmdline.Quote(parts[i])
		}
		command = strings.Join(parts, " ")
	}
	sessionID := ""
	if snap := p.snapshots[p.activeTab]; snap != nil {
		sessionID = snap.sessions[agent.ID]
	}
	if sessionID == "" {
		sessionID = p.sessionIDs[agent.ID]
	}
	prompts := p.conv.UserPrompts()
	p.status = "正在连接 " + agent.Name + "…"
	p.changed()
	// Start/load/new are blocking RPCs; run them off the frame lock so a slow
	// or hung agent cannot freeze the rest of the UI.
	go p.connectServer(ctx, cancel, gen, agent, command, sessionID, prompts)
}

// connectServer performs the asynchronous part of an agent switch. Every
// callback checks its generation so a replaced agent can never update views.
func (p *acpPanel) connectServer(ctx context.Context, cancel context.CancelFunc, gen uint64, agent state.AgentConfig, command, sessionID string, prompts []string) {
	var client *acp.Client
	client = acp.New(command, p.cwd, acpHost{ws: p.ws}, acp.Handlers{
		OnUpdate: func(id string, raw json.RawMessage) {
			go core.Update(func() {
				if p.isCurrentServer(gen) {
					p.applyUpdate(id, raw)
				}
			})
		},
		OnPermission: func(req acp.PermissionRequest) (string, error) {
			if !p.isCurrentServer(gen) {
				return "", ctx.Err()
			}
			reply := make(chan string, 1)
			go core.Update(func() {
				if !p.isCurrentServer(gen) {
					return
				}
				p.mu.Lock()
				p.approval = &approval{req: req, reply: reply}
				p.mu.Unlock()
			})
			select {
			case option := <-reply:
				return option, nil
			case <-ctx.Done():
				return "", ctx.Err()
			}
		},
		OnElicitation: func(req acp.ElicitationRequest) (acp.ElicitationResult, error) {
			cancel := acp.ElicitationResult{Action: "cancel"}
			if !p.isCurrentServer(gen) {
				return cancel, nil
			}
			reply := make(chan acp.ElicitationResult, 1)
			go core.Update(func() {
				if !p.isCurrentServer(gen) {
					return
				}
				p.mu.Lock()
				p.elicitation = p.newElicitation(req, reply)
				p.mu.Unlock()
			})
			select {
			case res := <-reply:
				return res, nil
			case <-ctx.Done():
				return cancel, nil
			}
		},
		OnDisconnect: func(err error) {
			go core.Update(func() {
				if !p.isCurrentServer(gen) {
					return
				}
				p.status = "连接断开：" + err.Error()
				p.busy = false
				p.changed()
			})
		},
	})
	handshake, stop := context.WithTimeout(ctx, connectTimeout)
	init, err := client.Start(handshake, "Forkdesk", version.String())
	stop()
	if err != nil {
		cancel()
		go core.Update(func() {
			if !p.isCurrentServer(gen) {
				return
			}
			p.status = fmt.Sprintf("连接失败：%v", err)
			p.appendSystem(p.status + "（stderr: " + strings.TrimSpace(client.Stderr()) + "）")
		})
		return
	}
	if !p.isCurrentServer(gen) {
		cancel()
		client.Close()
		return
	}

	resumed := false
	var options []acp.ConfigOption
	if init.Capabilities.LoadSession && sessionID != "" {
		loadCtx, stop := context.WithTimeout(ctx, connectTimeout)
		loaded, err := client.LoadSession(loadCtx, sessionID, p.cwd)
		stop()
		if err == nil {
			resumed = true
			options = loaded.ConfigOptions
		} else {
			log.Printf("acp: load %s: %v", sessionID, err)
		}
	}
	if !resumed {
		newCtx, stop := context.WithTimeout(ctx, connectTimeout)
		res, err := client.NewSession(newCtx, p.cwd)
		stop()
		if err != nil {
			cancel()
			client.Close()
			go core.Update(func() {
				if !p.isCurrentServer(gen) {
					return
				}
				p.status = "新建会话失败：" + err.Error()
				p.appendSystem(p.status)
			})
			return
		}
		sessionID = res.SessionID
		options = res.ConfigOptions
	}
	if !p.isCurrentServer(gen) {
		cancel()
		client.Close()
		return
	}
	core.Update(func() {
		if !p.isCurrentServer(gen) {
			return
		}
		p.client, p.ctx = client, ctx
		p.status = fmt.Sprintf("%s %s — %s", agent.Name, init.AgentInfo.Version, agent.Command)
		p.sessionID = sessionID
		p.sessionIDs[agent.ID] = sessionID
		if snap := p.snapshots[p.activeTab]; snap != nil {
			if snap.sessions == nil {
				snap.sessions = map[string]string{}
			}
			snap.sessions[agent.ID] = sessionID
		}
		p.serverSelect.SetValue(agent.ID)
		p.applyConfigOptions(options)
		// No hardcoded model/mode choice: apply only explicit user preferences
		// on both new and resumed sessions, otherwise keep the agent's default.
		p.applyPreferences(options)
		if !resumed && len(prompts) > 0 {
			p.appendSystem(fmt.Sprintf("已在 %s 上重建上下文（%d 条历史提问）", agent.Name, len(prompts)))
			p.busy = true
			go p.replay(ctx, client, sessionID, prompts)
		}
		p.changed()
	})
}

func (p *acpPanel) replay(ctx context.Context, client *acp.Client, sessionID string, prompts []string) {
	defer func() {
		go core.Update(func() {
			if p.client == client {
				p.busy = false
				p.status = "上下文重建完成"
			}
		})
	}()
	for _, text := range prompts {
		if ctx.Err() != nil {
			return
		}
		if _, err := client.Prompt(ctx, sessionID, text); err != nil {
			go core.Update(func() { p.appendSystem("上下文重建失败：" + err.Error()) })
			return
		}
	}
}

func (p *acpPanel) applyUpdate(sessionID string, raw json.RawMessage) {
	if sessionID != p.sessionID {
		return
	}
	var u struct {
		SessionUpdate string `json:"sessionUpdate"`
		Content       struct {
			Text string `json:"text"`
		} `json:"content"`
		Title         string          `json:"title"`
		Kind          string          `json:"kind"`
		Status        string          `json:"status"`
		ToolCallID    string          `json:"toolCallId"`
		ConfigOptions json.RawMessage `json:"configOptions"`
	}
	if json.Unmarshal(raw, &u) != nil {
		return
	}
	switch u.SessionUpdate {
	case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
		if u.Content.Text == "" {
			return
		}
		m := p.conv.AppendAgentChunk(u.Content.Text)
		var v *acpViewMessage
		created := false
		if len(p.views) > 0 && p.views[len(p.views)-1].id == m.ID {
			v = p.views[len(p.views)-1]
			v.text = m.Text
		} else {
			v, created = p.addView(*m), true
		}
		if !created && v.doc != nil {
			v.doc.Append(u.Content.Text)
		}
		if created {
			p.syncKeys()
			p.scroller.ScrollToEnd()
		}
		// The row re-renders from live text every frame; forcing a scroll or
		// rebuilding keys per chunk only causes visible jumping.
		p.changed()
	case "usage_update":
		var usage struct {
			Used uint64 `json:"used"`
			Size uint64 `json:"size"`
		}
		if json.Unmarshal(raw, &usage) == nil {
			p.usedTokens, p.windowTokens = usage.Used, usage.Size
			p.changed()
		}
	case "config_options_update":
		p.applyConfigOptions(acp.ParseConfigOptions(u.ConfigOptions))
		p.changed()
	case "tool_call", "tool_call_update", "plan":
		title := u.Title
		if title == "" {
			title = u.Kind
		}
		// ACP emits one tool_call followed by many tool_call_update events.
		// Refresh the original card instead of appending a new one for every
		// progress notification, which would bloat long conversations. An
		// update often carries only a status, so try it before the title check.
		if m := p.conv.UpdateTool(u.ToolCallID, title, u.Status); m != nil {
			for _, v := range p.views {
				if v.id == m.ID {
					v.tool, v.status = m.Tool, m.Status
					break
				}
			}
			p.changed()
			return
		}
		if title == "" {
			return
		}
		m := p.conv.AddTool(u.ToolCallID, title, u.Status)
		p.addView(*m)
		p.scroller.ScrollToEnd()
		p.changed()
	}
}

// Send queues a user prompt to the active agent.
func (p *acpPanel) Send(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if p.client == nil || p.sessionID == "" {
		p.appendSystem("请先在下方下拉框选择 Agent server")
		return
	}
	if p.busy {
		return
	}
	client, sessionID := p.client, p.sessionID
	m := p.conv.Add(conversation.User, text)
	p.addView(*m)
	p.prompt = ""
	p.syncKeys()
	p.scroller.ScrollToEnd()
	p.changed()
	p.busy = true
	go func() {
		reason, err := client.Prompt(p.ctx, sessionID, text)
		go core.Update(func() {
			if p.client != client {
				return
			}
			p.busy = false
			if err != nil {
				p.appendSystem("请求失败：" + err.Error())
			} else if reason != "" && reason != "end_turn" {
				p.status = "停止原因：" + reason
			}
		})
	}()
}

// Cancel stops the current prompt.
func (p *acpPanel) Cancel() {
	if p.client != nil && p.sessionID != "" {
		if err := p.client.Cancel(p.sessionID); err != nil {
			p.status = "停止失败：" + err.Error()
		}
		p.busy = false
	}
}

func (p *acpPanel) switchServer() {
	if len(p.agents) < 2 {
		p.appendSystem("当前只配置了一个 agent server；可用 -agent 指定其它 server")
		return
	}
	p.useServer((p.active + 1) % len(p.agents))
}

func (p *acpPanel) resolveApproval(optionID string) {
	p.mu.Lock()
	a := p.approval
	p.approval = nil
	p.mu.Unlock()
	if a != nil {
		a.reply <- optionID
	}
}

// newElicitation builds editable fields from the agent's flat form schema.
// The user can review and modify every value before submitting it.
func (p *acpPanel) newElicitation(req acp.ElicitationRequest, reply chan acp.ElicitationResult) *elicitationState {
	s := &elicitationState{req: req, reply: reply}
	for _, prop := range acp.ParseElicitationSchema(req.RequestedSchema).Properties {
		f := elicitationField{name: prop.Name, title: prop.Title}
		if f.title == "" {
			f.title = prop.Name
		}
		if options := prop.Options(); len(options) > 0 {
			sel := kit.Select("").Hint(f.title).Size(scaledDP(28))
			entries := make([]kit.SelectOption, 0, len(options))
			for _, o := range options {
				entries = append(entries, kit.SelectOption{Value: o.Const, Label: o.Title})
			}
			sel.SetEntries(entries...)
			sel.SetValue(entries[0].Value)
			f.selectView = sel
		} else {
			input := kit.Input(f.title)
			var def string
			if len(prop.Default) > 0 {
				_ = json.Unmarshal(prop.Default, &def)
			}
			input.SetValue(def)
			f.input = input
		}
		s.fields = append(s.fields, f)
	}
	return s
}

func (p *acpPanel) resolveElicitation(action string) {
	p.mu.Lock()
	e := p.elicitation
	p.elicitation = nil
	p.mu.Unlock()
	if e == nil || e.reply == nil {
		return
	}
	result := acp.ElicitationResult{Action: action}
	if action == "accept" {
		content := make(map[string]any, len(e.fields))
		for _, f := range e.fields {
			if f.selectView != nil {
				content[f.name] = f.selectView.Value()
			} else if f.input != nil {
				content[f.name] = f.input.Value()
			}
		}
		result.Content = content
	}
	select {
	case e.reply <- result:
	default:
	}
}

// Transcript, Sessions and ActiveAgentID are persisted with workspace state.
func (p *acpPanel) Transcript() json.RawMessage {
	if p.conv == nil || len(p.conv.Messages) == 0 {
		return nil
	}
	data, _ := p.conv.Marshal()
	return data
}

func (p *acpPanel) Sessions() map[string]string { return p.sessionIDs }

func (p *acpPanel) Agents() []state.AgentConfig { return p.agents }

func (p *acpPanel) Config() map[string]string { return p.configPrefs }

// TabsState returns all conversation tabs for persistence.
func (p *acpPanel) TabsState() []state.ACPTabState {
	p.snapshotCurrent()
	out := make([]state.ACPTabState, 0, len(p.tabOrder))
	for _, id := range p.tabOrder {
		snap := p.snapshots[id]
		if snap == nil {
			continue
		}
		transcript, _ := snap.conv.Marshal()
		out = append(out, state.ACPTabState{
			ID: snap.id, Title: snap.title, TitleLocked: snap.titleLocked,
			Sessions: snap.sessions, Transcript: transcript,
		})
	}
	return out
}

func (p *acpPanel) ActiveTab() string { return p.activeTab }

func compactTokens(n uint64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	default:
		return strconv.FormatUint(n, 10)
	}
}

func (p *acpPanel) usageText() string {
	if p.usedTokens == 0 && p.windowTokens == 0 {
		return "—\n—"
	}
	return compactTokens(p.usedTokens) + "\n" + compactTokens(p.windowTokens)
}

func safeFileName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x20, r == '<', r == '>', r == ':', r == '"', r == '/', r == '\\', r == '|', r == '?', r == '*':
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.Trim(strings.TrimSpace(b.String()), ". ")
	if len([]rune(out)) > 80 {
		out = string([]rune(out)[:80])
	}
	return out
}

func (p *acpPanel) currentTitle() string {
	if snap := p.snapshots[p.activeTab]; snap != nil && snap.title != "" {
		return snap.title
	}
	return titleFromConv(p.conv)
}

// ExportCurrent saves the active conversation as a Markdown file in the
// workspace root, named "<tab title>_YYYYMMDDHHmmss.md".
func (p *acpPanel) ExportCurrent() {
	if p.conv == nil || len(p.conv.Messages) == 0 {
		p.appendSystem("当前会话为空，无需导出")
		return
	}
	title := p.currentTitle()
	name := safeFileName(title)
	if name == "" {
		name = "会话"
	}
	name += "_" + time.Now().Format("20060102150405") + ".md"
	path := filepath.Join(p.cwd, name)
	now := time.Now()
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", title)
	fmt.Fprintf(&b, "- 导出时间：%s\n", now.Format("2006-01-02 15:04:05"))
	if id := p.agentID(); id != "" {
		fmt.Fprintf(&b, "- Agent：%s\n", id)
	}
	b.WriteString("\n---\n\n")
	for _, m := range p.conv.Messages {
		switch m.Role {
		case conversation.User:
			b.WriteString("## 我\n\n")
		case conversation.Agent:
			b.WriteString("## Agent\n\n")
		case conversation.Tool:
			fmt.Fprintf(&b, "## 工具：%s\n\n", m.Tool)
		case conversation.System:
			b.WriteString("## 系统\n\n")
		}
		text := m.Text
		if m.Role == conversation.Tool && m.Status != "" {
			if text != "" {
				text += "\n\n"
			}
			text += "状态：" + m.Status
		}
		b.WriteString(text)
		b.WriteString("\n\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		p.appendSystem("导出失败：" + err.Error())
		return
	}
	p.appendSystem("已导出会话：" + path)
}

// CloseActive closes the selected conversation tab. p.active is the *agent*
// index, so the tab must be located by activeTab rather than by that index.
func (p *acpPanel) CloseActive() {
	for i, id := range p.tabOrder {
		if id == p.activeTab {
			p.closeTab(i)
			return
		}
	}
}

func (p *acpPanel) ActiveAgentID() string {
	if p.client != nil && p.active < len(p.agents) {
		return p.agents[p.active].ID
	}
	return ""
}

func (p *acpPanel) Render(cx *el.Context) el.Element {
	p.sendButton.SetDisabled(p.busy)
	p.stopButton.SetDisabled(!p.busy)
	header := el.Div().Row().Gap(scaledDP(8)).Items(el.Center).NoShrink().Child(
		el.Div().Grow().MinW(el.Dp(0)).Child(p.tabs.Render(cx)),
		kit.Button("导出", p.ExportCurrent).Name("导出当前会话").Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
		kit.Button("+", p.newTab).Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
		kit.Button("×", func() { p.CloseActive() }).Name("关闭当前会话").Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
	)
	body := el.Div().Flex(1).MinH(el.Dp(0)).Child(p.scroller.Render(cx))
	var approvalView el.Element
	p.mu.Lock()
	a := p.approval
	p.mu.Unlock()
	if a != nil {
		card := el.Div().P(scaledDP(8)).Gap(scaledDP(8)).Child(el.Text("工具审批：" + a.req.ToolCall.Title))
		options := el.Div().Row().Wrap().Gap(scaledDP(8)).Items(el.Center)
		for _, option := range a.req.Options {
			id := option.OptionID
			options.Child(kit.Button(option.Name, func() { p.resolveApproval(id) }).Size(scaledDP(28)).Render(cx))
		}
		card.Child(options)
		approvalView = card
	}
	p.mu.Lock()
	e := p.elicitation
	p.mu.Unlock()
	var elicitationView el.Element
	if e != nil {
		card := el.Div().P(scaledDP(8)).Gap(scaledDP(8)).Child(el.Text("问题：" + e.req.Message))
		for _, f := range e.fields {
			row := el.Div().Row().Gap(scaledDP(8)).Items(el.Center).NoShrink().Child(
				el.Text(f.title).MinW(el.Sp(80)).MaxLines(1),
			)
			if f.selectView != nil {
				row.Child(el.Div().Grow().MinW(el.Dp(0)).Child(f.selectView.Render(cx)))
			} else if f.input != nil {
				row.Child(el.Div().Grow().MinW(el.Dp(0)).Child(f.input.Render(cx)))
			}
			card.Child(row)
		}
		actions := el.Div().Row().Wrap().Gap(scaledDP(8)).Items(el.Center).Child(
			kit.Button("提交", func() { p.resolveElicitation("accept") }).Variant(kit.ButtonPrimary).Size(scaledDP(28)).Render(cx),
			kit.Button("拒绝", func() { p.resolveElicitation("decline") }).Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
			kit.Button("取消", func() { p.resolveElicitation("cancel") }).Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
		)
		card.Child(actions)
		elicitationView = card
	}
	// Fixed-width action column: buttons fill it via ButtonView.Width, so the
	// left edge stays tight against the input while the right edge lines up
	// with the effort select and the usage label below.
	action := func(b *kit.ButtonView) el.Element {
		return el.Div().W(el.Sp(48)).NoShrink().Child(b.Render(cx))
	}
	actions := el.Div().Col().Gap(scaledDP(4)).NoShrink().W(el.Sp(48)).Child(
		action(p.sendButton),
		action(p.stopButton),
		el.Div().W(el.Sp(48)).NoShrink().Items(el.End).Child(
			el.Text(p.usageText()).TextSize(theme.TextXs).TextColor(theme.Muted).TextAlign(el.End).MaxLines(2),
		),
	)
	// No bottom padding: the text field's own bottom border sits exactly on the
	// row edge, so the separator below is not separated by a stray gap.
	// Items(Stretch) makes the text area fill the row height; with Center its
	// bottom border floats above the row and looks covered by the config row.
	input := el.Div().Row().Gap(scaledDP(8)).Items(el.Stretch).Px(scaledDP(8)).Pt(scaledDP(4)).Pb(0).
		H(el.Sp(float32(theme.BodySize)*6+16)).NoShrink().Child(
		el.TextArea().ID("acp-prompt").Name("消息").Placeholder("输入问题；Enter 发送，Shift+Enter 换行").Bind(&p.prompt).
			CaptureKeys(string(key.NameReturn)).
			OnKey(func(e el.KeyEvent) bool {
				if e.State == el.KeyPress && e.Name == string(key.NameReturn) {
					p.Send(p.prompt)
					return true
				}
				return false
			}).Grow(),
		actions,
	)
	// Four selects on one row, directly under the input with aligned edges.
	// Model names are long: give the model select most of the row.
	selects := el.Div().Row().Gap(scaledDP(8)).Items(el.Center).Px(scaledDP(8)).Pt(scaledDP(4)).Pb(scaledDP(4)).NoShrink().Child(
		el.Div().Flex(0.18).MinW(el.Dp(0)).Child(p.serverSelect.Render(cx)),
		el.Div().Flex(0.15).MinW(el.Dp(0)).Child(p.modeSelect.Render(cx)),
		el.Div().Flex(0.5).MinW(el.Dp(0)).Child(p.modelSelect.Render(cx)),
		el.Div().Flex(0.17).MinW(el.Dp(0)).Child(p.thoughtSelect.Render(cx)),
	)
	// HFull makes Flex(1) above resolve to the real panel height, so the input
	// block is pinned to the bottom edge of the session panel.
	out := el.Div().HFull().Child(header, body)
	if approvalView != nil {
		out.Child(approvalView)
	}
	if elicitationView != nil {
		out.Child(elicitationView)
	}
	if rename := p.renaming; rename != nil {
		panel := el.Div().Gap(scaledDP(8)).P(scaledDP(8)).Rounded(theme.RadiusMd).Bg(theme.Surface).Border(1, theme.Border).Child(
			el.Text("重命名会话"),
			rename.input.Render(cx),
			el.Div().Row().Gap(scaledDP(8)).Items(el.Center).Child(
				kit.Button("取消", func() { p.cancelRename(rename.id) }).Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
				kit.Button("确定", func() { p.commitRename(rename.id, rename.input.Value()) }).Variant(kit.ButtonPrimary).Size(scaledDP(28)).Render(cx),
			),
		)
		cx.Overlay(rename, el.Anchored("acp-tab-title-"+rename.id, panel).
			Modal().TrapFocus().OnDismiss(func() { p.cancelRename(rename.id) }))
	}
	return out.Child(el.Div().NoShrink().P(0).Child(input, selects))
}
