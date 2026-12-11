package ui

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dyike/keel/ui/core"
	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/kit"
	"github.com/dyike/keel/ui/markdown"

	"forkdesk/internal/preview"
	"forkdesk/internal/watch"
	"forkdesk/internal/workspace"
)

type previewFile struct {
	rel    string
	kind   preview.Kind
	editor *kit.CodeEditorView
	doc    *markdown.Doc
	imgSrc image.Image
	img    *kit.ImageView
	meta   string
	err    string
	raw    string
}

// previewPanel shows the selected workspace file in dockable tabs.
type previewPanel struct {
	ws     *workspace.Workspace
	onEdit func(rel string)
	files  []*previewFile
	active int
	tabs   *kit.TabsView

	watchMu sync.Mutex
	stamps  map[string]fileStamp
	watcher *watch.Watcher
	vw, vh  float32
}

// SetViewport gives the preview the available size from the dock layout so
// images can fit both width and height.
func (p *previewPanel) SetViewport(w, h float32) { p.vw, p.vh = w, h }

type fileStamp struct {
	size int64
	mod  time.Time
}

func newPreviewPanel(ws *workspace.Workspace, onEdit func(string)) *previewPanel {
	p := &previewPanel{ws: ws, onEdit: onEdit, stamps: map[string]fileStamp{}}
	p.watcher = watch.New(p.onWatch)
	p.tabs = kit.Tabs()
	p.tabs.OnChange(func(i int) { p.selectTab(i) })
	p.tabs.Closable(func(i int) { p.closeTab(i) })
	return p
}

func (p *previewPanel) current() *previewFile {
	if p.active < 0 || p.active >= len(p.files) {
		return nil
	}
	return p.files[p.active]
}

func (p *previewPanel) Path() string {
	if f := p.current(); f != nil {
		return f.rel
	}
	return ""
}

// Paths returns open file paths for persistence.
func (p *previewPanel) Paths() []string {
	out := make([]string, 0, len(p.files))
	for _, f := range p.files {
		out = append(out, f.rel)
	}
	return out
}

func (p *previewPanel) ActiveIndex() int { return p.active }

// CloseActive closes the selected preview tab.
func (p *previewPanel) CloseActive() {
	if len(p.files) > 0 {
		p.closeTab(p.active)
	}
}

func (p *previewPanel) SetActive(i int) {
	if i >= 0 && i < len(p.files) {
		p.active = i
		p.tabs.SetValue(i)
	}
}

func (p *previewPanel) selectTab(i int) {
	if i < 0 || i >= len(p.files) || i == p.active {
		return
	}
	p.active = i
}

func (p *previewPanel) closeTab(i int) {
	if i < 0 || i >= len(p.files) {
		return
	}
	p.watchMu.Lock()
	delete(p.stamps, p.files[i].rel)
	full, _ := p.ws.Full(p.files[i].rel)
	dir := filepath.Dir(full)
	stillOpen := false
	for rel := range p.stamps {
		if other, err := p.ws.Full(rel); err == nil && filepath.Dir(other) == dir {
			stillOpen = true
			break
		}
	}
	p.watchMu.Unlock()
	if !stillOpen && dir != "" {
		p.watcher.Remove(dir)
	}
	p.files = append(p.files[:i], p.files[i+1:]...)
	if p.active >= len(p.files) {
		p.active = len(p.files) - 1
	}
	if p.active < 0 {
		p.active = 0
	}
	p.rebuildTabs()
}

func (p *previewPanel) rebuildTabs() {
	tabs := kit.Tabs().Height(scaledDP(28))
	for _, f := range p.files {
		tabs.Add(filepath.Base(f.rel), nil)
	}
	tabs.OnChange(func(i int) { p.selectTab(i) })
	tabs.Closable(func(i int) { p.closeTab(i) })
	if len(p.files) > 0 {
		tabs.SetValue(p.active)
	}
	p.tabs = tabs
}

// Open loads a workspace-relative file, selecting an existing tab if present.
func (p *previewPanel) Open(rel string) {
	for i, f := range p.files {
		if f.rel == rel {
			p.active = i
			p.tabs.SetValue(i)
			return
		}
	}
	f := &previewFile{rel: rel}
	f.editor = kit.CodeEditor("").Fill().Name("预览")
	f.editor.SetReadOnly(true)
	p.load(f, rel)
	p.files = append(p.files, f)
	p.active = len(p.files) - 1
	p.rebuildTabs()
}

func (p *previewPanel) load(f *previewFile, rel string) {
	full, err := p.ws.Full(rel)
	if err != nil {
		f.err, f.raw = err.Error(), ""
		return
	}
	if st, err := os.Stat(full); err == nil {
		p.watchMu.Lock()
		p.stamps[rel] = fileStamp{size: st.Size(), mod: st.ModTime()}
		p.watchMu.Unlock()
		p.watcher.Add(filepath.Dir(full))
	}
	info, err := preview.Load(full)
	if err != nil {
		f.err, f.raw = err.Error(), ""
		return
	}
	f.err, f.kind, f.meta, f.raw = "", info.Kind, preview.Metadata(info), expandTabs(string(info.Bytes), int(scaledDP(4)))
	f.doc, f.img = nil, nil
	switch info.Kind {
	case preview.Text:
		f.editor.Language(language(rel))
		f.editor.SetValue(f.raw)
	case preview.Markdown:
		f.doc = markdown.New(f.raw).NoCache()
		f.editor.Language("markdown")
		f.editor.SetValue(f.raw)
	case preview.Image:
		img, _, err := image.Decode(bytes.NewReader(info.Bytes))
		if err != nil {
			f.err = err.Error()
			f.imgSrc = nil
		} else {
			f.imgSrc = img
		}
		f.img = nil
	}
}

// Start subscribes the directories of open files to native change
// notifications. No periodic stat loop runs while the workspace is idle.
func (p *previewPanel) Start() {
	p.watchMu.Lock()
	rels := make([]string, 0, len(p.stamps))
	for rel := range p.stamps {
		rels = append(rels, rel)
	}
	p.watchMu.Unlock()
	for _, rel := range rels {
		if full, err := p.ws.Full(rel); err == nil {
			p.watcher.Add(filepath.Dir(full))
		}
	}
}

func (p *previewPanel) onWatch(dir string, names []string) {
	if len(names) == 0 {
		// The watch itself failed (e.g. the directory was replaced); recheck
		// every open file that lived there.
		p.watchMu.Lock()
		for rel := range p.stamps {
			if full, err := p.ws.Full(rel); err == nil && filepath.Dir(full) == dir {
				names = append(names, filepath.Base(full))
			}
		}
		p.watchMu.Unlock()
	}
	for _, name := range names {
		full := filepath.Join(dir, name)
		rel, err := p.ws.Rel(full)
		if err != nil {
			continue
		}
		core.Update(func() {
			p.watchMu.Lock()
			_, watched := p.stamps[rel]
			p.watchMu.Unlock()
			if !watched {
				return
			}
			st, err := os.Stat(full)
			if err != nil {
				if os.IsNotExist(err) {
					p.watchMu.Lock()
					delete(p.stamps, rel)
					p.watchMu.Unlock()
				}
				return
			}
			stamp := fileStamp{size: st.Size(), mod: st.ModTime()}
			p.watchMu.Lock()
			old := p.stamps[rel]
			p.stamps[rel] = stamp
			p.watchMu.Unlock()
			if stamp.size == old.size && stamp.mod.Equal(old.mod) {
				return
			}
			for _, f := range p.files {
				if f.rel == rel {
					p.load(f, rel)
					break
				}
			}
		})
	}
}

// expandTabs renders tab stops as spaces: Gio's text shaper treats TAB as a
// missing glyph and would show a box.
func expandTabs(s string, width int) string {
	if !strings.ContainsRune(s, '\t') {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := width - col%width
			for i := 0; i < n; i++ {
				b.WriteByte(' ')
			}
			col += n
			continue
		}
		b.WriteRune(r)
		if r == '\n' {
			col = 0
		} else {
			col++
		}
	}
	return b.String()
}

func language(rel string) string {
	switch strings.ToLower(filepath.Ext(rel)) {
	case ".go":
		return "go"
	case ".js", ".jsx", ".ts", ".tsx":
		return "javascript"
	case ".py":
		return "python"
	case ".json":
		return "json"
	case ".md", ".markdown":
		return "markdown"
	case ".html", ".htm":
		return "html"
	case ".css":
		return "css"
	case ".sql":
		return "sql"
	case ".sh", ".bat", ".ps1":
		return "shell"
	}
	return ""
}

func (p *previewPanel) Render(cx *el.Context) el.Element {
	f := p.current()
	header := el.Div().Row().Gap(scaledDP(8)).Items(el.Center).NoShrink().Child(
		el.Div().Grow().MinW(el.Dp(0)).Child(p.tabs.Render(cx)),
	)
	if f == nil {
		return el.Div().Child(header, el.Div().Grow().MinH(el.Dp(0)).Child(el.Text("从左侧文件树选择文件预览")))
	}
	header.Child(kit.Button("文本编辑", func() {
		if p.onEdit != nil {
			p.onEdit(f.rel)
		}
	}).Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx))
	header.Child(kit.Button("×", func() { p.CloseActive() }).Name("关闭当前预览").Variant(kit.ButtonSecondary).Size(scaledDP(28)).Render(cx))

	body := el.Div().Grow().MinH(el.Dp(0))
	switch {
	case f.err != "":
		body.Child(el.Text("预览失败：" + f.err))
	case f.kind == preview.Text:
		body.Child(el.Div().ID("preview-scroll-" + f.rel).Flex(1).Child(f.editor.Render(cx)))
	case f.kind == preview.Markdown && f.doc != nil:
		body.Child(el.Div().ID("preview-scroll-" + f.rel).Flex(1).ScrollY().Child(f.doc.Render(cx)))
	case f.kind == preview.Image && f.imgSrc != nil:
		w, h := p.vw-scaledDP(16), p.vh-scaledDP(16)
		if w < 80 {
			w = 320
		}
		if h < 80 {
			h = 240
		}
		f.img = kit.Image(f.imgSrc, f.rel).Size(w, h).Fit(kit.ImageContain)
		body.Child(el.Div().ID("preview-scroll-" + f.rel).Flex(1).ScrollY().Child(f.img.Render(cx)))
	default:
		body.Child(el.Div().ID("preview-scroll-" + f.rel).Flex(1).ScrollY().Child(el.Text(f.meta)))
	}
	return el.Div().Child(header, body)
}
