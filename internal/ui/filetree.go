package ui

import (
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/dyike/keel/ui/core"
	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/kit"
	"github.com/dyike/keel/ui/theme"

	"forkdesk/internal/watch"
	"forkdesk/internal/workspace"
)

// fileTree maps workspace paths to lazy Keel tree nodes.
type fileTree struct {
	ws       *workspace.Workspace
	view     *kit.TreeView
	dirs     map[string]bool
	saved    map[string]bool
	onSelect func(rel string)
	onExpand func(rel string, open bool)

	watchMu sync.Mutex
	snap    map[string][]workspace.Entry
	gen     uint64
	watcher *watch.Watcher
}

func newFileTree(ws *workspace.Workspace, onSelect func(string), onExpand func(string, bool)) *fileTree {
	f := &fileTree{
		ws: ws, dirs: map[string]bool{}, saved: map[string]bool{},
		snap: map[string][]workspace.Entry{}, onSelect: onSelect, onExpand: onExpand,
	}
	f.watcher = watch.New(f.onWatch)
	roots := f.nodes("")
	f.view = kit.Tree(roots...).RowHeight(scaledDP(28)).Indent(scaledDP(16)).Fill().Plain().RenderItem(func(ctx kit.TreeItemContext) el.View {
		return el.ViewFunc(func(*el.Context) el.Element {
			return el.Text(ctx.Label).TextSize(theme.TextMd).MaxLines(1).Py(scaledDP(2)).Grow()
		})
	})
	selectFile := func(id string) {
		if !f.dirs[id] && id != "" {
			f.onSelect(id)
		}
	}
	f.view.OnChange(selectFile)
	// Activating an already-selected node does not fire OnChange. Without this,
	// reopening a closed preview tab by clicking the same file does nothing.
	f.view.OnActivate(selectFile)
	f.view.OnExpand(func(id string, open bool) {
		if !open {
			delete(f.saved, id)
		}
		if f.onExpand != nil {
			f.onExpand(id, open)
		}
	})
	f.view.OnLoad(func(id string, token uint64) {
		go func() {
			entries, err := f.ws.Children(id)
			core.Update(func() {
				if err != nil {
					f.view.SetChildError(id, token, err.Error())
					return
				}
				f.view.SetChildResults(id, token, f.nodesFor(id, entries)...)
				// Reopen branches whose contents were not loaded at startup.
				for p := range f.saved {
					if parent, _, ok := strings.Cut(p, "/"); ok && parent == id && f.dirs[p] {
						f.view.SetExpanded(p, true)
					}
				}
			})
		}()
	})
	return f
}

func (f *fileTree) nodes(rel string) []*kit.TreeNode {
	entries, err := f.ws.Children(rel)
	if err != nil {
		return nil
	}
	return f.nodesFor(rel, entries)
}

func (f *fileTree) nodesFor(parent string, entries []workspace.Entry) []*kit.TreeNode {
	out := make([]*kit.TreeNode, 0, len(entries))
	for _, e := range entries {
		f.dirs[e.Rel] = e.IsDir
		out = append(out, &kit.TreeNode{ID: e.Rel, Label: e.Name, Lazy: e.IsDir})
	}
	f.watchMu.Lock()
	f.snap[parent] = slices.Clone(entries)
	f.watchMu.Unlock()
	if full, err := f.ws.Full(parent); err == nil {
		f.watcher.Add(full)
	}
	return out
}

// Start subscribes the root and every loaded directory to native change
// notifications. No periodic scan runs while the workspace is idle.
func (f *fileTree) Start() {
	f.watcher.Add(f.ws.Root)
	f.watchMu.Lock()
	paths := make([]string, 0, len(f.snap))
	for p := range f.snap {
		paths = append(paths, p)
	}
	f.watchMu.Unlock()
	for _, rel := range paths {
		if full, err := f.ws.Full(rel); err == nil {
			f.watcher.Add(full)
		}
	}
}

func (f *fileTree) onWatch(dir string, _ []string) {
	rel, err := f.ws.Rel(dir)
	if err != nil {
		return
	}
	// Workspace.Rel(root) returns ".", but every tree snapshot and view ID uses
	// "" for the root. Without this normalization root changes are dropped and
	// newly added files never appear.
	if rel == "." {
		rel = ""
	}
	f.refresh(rel)
}

func (f *fileTree) refresh(rel string) {
	entries, err := f.ws.Children(rel)
	if err != nil {
		// Stop watching directories that were deleted; otherwise the watch
		// table grows with every branch ever expanded.
		if os.IsNotExist(err) && rel != "" {
			f.watchMu.Lock()
			delete(f.snap, rel)
			f.watchMu.Unlock()
			if full, fullErr := f.ws.Full(rel); fullErr == nil {
				f.watcher.Remove(full)
			}
		}
		return
	}
	f.watchMu.Lock()
	gen := f.gen
	changed := !sameEntries(f.snap[rel], entries)
	f.snap[rel] = slices.Clone(entries)
	f.watchMu.Unlock()
	if !changed {
		return
	}
	core.Update(func() {
		f.watchMu.Lock()
		stale := gen != f.gen
		f.watchMu.Unlock()
		if stale {
			return
		}
		nodes := f.nodesFor(rel, entries)
		if rel == "" {
			f.view.SetRoots(nodes...)
			return
		}
		if f.view.Node(rel) == nil {
			return
		}
		_ = f.view.SetChildren(rel, nodes...)
	})
}

func sameEntries(a, b []workspace.Entry) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Rel != b[i].Rel || a[i].IsDir != b[i].IsDir ||
			a[i].Size != b[i].Size || !a[i].ModTime.Equal(b[i].ModTime) {
			return false
		}
	}
	return true
}

// RestoreExpanded reopens saved branches; directory contents load lazily.
func (f *fileTree) RestoreExpanded(paths []string) {
	for _, p := range paths {
		f.saved[p] = true
		if f.dirs[p] {
			f.view.SetExpanded(p, true)
		}
	}
}

// Expanded returns open directory paths for persistence. Colapsed branches stay
// in the saved set so a later load can reopen their children.
func (f *fileTree) Expanded() []string {
	open := map[string]bool{}
	for p := range f.saved {
		if f.view.Expanded(p) {
			open[p] = true
		}
	}
	for p := range f.dirs {
		if f.view.Expanded(p) {
			open[p] = true
		}
	}
	out := slices.Collect(maps.Keys(open))
	slices.Sort(out)
	return out
}

func (f *fileTree) View() el.View { return f.view }
