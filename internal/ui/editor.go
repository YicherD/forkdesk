package ui

import (
	"os"
	"path/filepath"

	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/kit"

	"forkdesk/internal/workspace"
)

type editorFile struct {
	rel   string
	view  *kit.CodeEditorView
	dirty bool
}

// editorPanel is an in-app, editable workspace file tab based on Keel's
// CodeEditor, so line numbers and its scrollbar are available.
type editorPanel struct {
	ws       *workspace.Workspace
	files    []*editorFile
	active   int
	tabs     *kit.TabsView
	onChange func()
}

func newEditorPanel(ws *workspace.Workspace, onChange func()) *editorPanel {
	e := &editorPanel{ws: ws, onChange: onChange}
	e.tabs = kit.Tabs()
	e.tabs.OnChange(func(i int) { e.selectTab(i) })
	e.tabs.Closable(func(i int) { e.closeTab(i) })
	return e
}

func (e *editorPanel) current() *editorFile {
	if e.active < 0 || e.active >= len(e.files) {
		return nil
	}
	return e.files[e.active]
}

func (e *editorPanel) Path() string {
	if f := e.current(); f != nil {
		return f.rel
	}
	return ""
}

func (e *editorPanel) Paths() []string {
	out := make([]string, 0, len(e.files))
	for _, f := range e.files {
		out = append(out, f.rel)
	}
	return out
}

func (e *editorPanel) ActiveIndex() int { return e.active }

// CloseActive closes the selected editor tab.
func (e *editorPanel) CloseActive() {
	if len(e.files) > 0 {
		e.closeTab(e.active)
	}
}

func (e *editorPanel) SetActive(i int) {
	if i >= 0 && i < len(e.files) {
		e.active = i
		e.tabs.SetValue(i)
	}
}

func (e *editorPanel) selectTab(i int) {
	if i < 0 || i >= len(e.files) || i == e.active {
		return
	}
	e.active = i
}

func (e *editorPanel) closeTab(i int) {
	if i < 0 || i >= len(e.files) {
		return
	}
	f := e.files[i]
	if f.dirty {
		_ = e.saveFile(f)
	}
	e.files = append(e.files[:i], e.files[i+1:]...)
	if e.active >= len(e.files) {
		e.active = len(e.files) - 1
	}
	if e.active < 0 {
		e.active = 0
	}
	e.rebuildTabs()
	e.changed()
}

func (e *editorPanel) rebuildTabs() {
	tabs := kit.Tabs().Height(scaledDP(28))
	for _, f := range e.files {
		title := filepath.Base(f.rel)
		if f.dirty {
			title += "*"
		}
		tabs.Add(title, nil)
	}
	tabs.OnChange(func(i int) { e.selectTab(i) })
	tabs.Closable(func(i int) { e.closeTab(i) })
	if len(e.files) > 0 {
		tabs.SetValue(e.active)
	}
	e.tabs = tabs
}

func (e *editorPanel) syncTabTitle(f *editorFile) {
	for i, item := range e.files {
		if item != f || i >= e.tabs.Len() {
			continue
		}
		title := filepath.Base(f.rel)
		if f.dirty {
			title += "*"
		}
		e.tabs.SetItem(i, kit.TabItem{Title: title})
		break
	}
}

func (e *editorPanel) changed() {
	if e.onChange != nil {
		e.onChange()
	}
}

// Open loads a workspace-relative file, selecting an existing tab if present.
func (e *editorPanel) Open(rel string) {
	for i, f := range e.files {
		if f.rel == rel {
			e.active = i
			e.tabs.SetValue(i)
			return
		}
	}
	f := &editorFile{rel: rel}
	f.view = kit.CodeEditor("").Fill().Name("工作区文件编辑")
	f.view.Language(language(rel))
	f.view.OnSave(func() { _ = e.Save() })
	f.view.OnChange(func(string) {
		if f.dirty {
			return
		}
		f.dirty = true
		e.syncTabTitle(f)
		e.changed()
	})
	var full string
	var err error
	if filepath.IsAbs(rel) {
		full = rel
	} else {
		full, err = e.ws.Full(rel)
	}
	if err == nil {
		var data []byte
		data, err = os.ReadFile(full)
		if err == nil {
			f.view.SetValue(expandTabs(string(data), 4))
		}
	}
	e.files = append(e.files, f)
	e.active = len(e.files) - 1
	e.rebuildTabs()
	e.changed()
}

func (e *editorPanel) saveFile(f *editorFile) error {
	if f == nil || f.rel == "" {
		return nil
	}
	var full string
	var err error
	if filepath.IsAbs(f.rel) {
		full = f.rel
	} else {
		full, err = e.ws.Full(f.rel)
	}
	if err != nil {
		return err
	}
	if err := os.WriteFile(full, []byte(f.view.Value()), 0o644); err != nil {
		return err
	}
	f.dirty = false
	e.syncTabTitle(f)
	return nil
}

// Save writes the active buffer back to its workspace file.
func (e *editorPanel) Save() error {
	f := e.current()
	if f == nil {
		return nil
	}
	err := e.saveFile(f)
	e.changed()
	return err
}

func (e *editorPanel) Render(cx *el.Context) el.Element {
	cx.Shortcut("mod+s", func() { _ = e.Save() })
	f := e.current()
	if f == nil {
		return el.Div().Flex(1).MinH(el.Dp(0)).Child(el.Text("从左侧文件树打开文件编辑"))
	}
	header := el.Div().Row().Gap(scaledDP(8)).Items(el.Center).NoShrink().Child(
		el.Div().Grow().MinW(el.Dp(0)).Child(e.tabs.Render(cx)),
		kit.Button("保存", func() { _ = e.Save() }).Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
		kit.Button("×", func() { e.CloseActive() }).Name("关闭当前编辑").Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx),
	)
	body := el.Div().Flex(1).MinH(el.Dp(0)).Items(el.Stretch).Child(f.view.Render(cx))
	return el.Div().HFull().Child(header, body)
}
