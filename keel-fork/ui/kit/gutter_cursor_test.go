package kit

import (
	"testing"

	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/internal/uitest"
)

func TestGutterCursorKeepsFoldClick(t *testing.T) {
	ed := CodeEditor("func f() {\n\tx := 1\n}\n").Height(200)
	view := el.ViewFunc(func(cx *el.Context) el.Element { return el.Div().P(0).Child(ed.Render(cx)) })
	h := uitest.New(el.Root(view))
	h.Frame()
	h.Click(4, 8)
	h.Frame()
	t.Logf("folded=%v", ed.Folded(0))
	if !ed.Folded(0) {
		t.Fatal("fold arrow no longer clickable")
	}
}
