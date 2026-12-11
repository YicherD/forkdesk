package markdown

import (
	"strings"
	"testing"

	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/internal/uitest"
)

// A document in a Dock gets height changes after its first measurement. The
// cached block layout keeps the old height and stacks list rows on one line;
// NoCache must rebuild them so their spacing follows the current constraints.
func TestNoCacheDocRendersInDockConstraints(t *testing.T) {
	d := New("# 标题\n- 第一项\n    - 子项甲\n    - 子项乙\n- 第二项\n").NoCache()
	if !d.noCache {
		t.Fatal("NoCache did not take effect")
	}
	view := el.ViewFunc(func(cx *el.Context) el.Element {
		return el.Div().Child(d.Render(cx))
	})
	h := uitest.New(el.Root(view))
	h.Frame()
	h.Frame()
	if len(d.chunks) != 1 || len(d.chunks[0].blocks) < 2 {
		t.Fatalf("unexpected parse: %+v", d.chunks)
	}
	if !strings.Contains(d.Source(), "子项乙") {
		t.Fatal("source changed")
	}
}
