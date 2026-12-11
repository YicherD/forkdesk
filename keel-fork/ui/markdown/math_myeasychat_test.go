package markdown

import (
	"strings"
	"testing"
)

func TestMyEasyChatUnitExpression(t *testing.T) {
	const src = `\mathrm{N\cdot m\cdot s/rad}`
	n := parseMath(src)
	if n == nil {
		t.Fatalf("expression fell back to source: %s", src)
	}
	t.Logf("leaf=%q", leafText(n))
	got := leafText(n)
	if strings.Contains(got, `\cdot`) || !strings.Contains(got, "⋅") {
		t.Errorf("leaf = %q, want rendered ⋅ instead of raw command", got)
	}
}

func TestMyEasyChatUnitScripts(t *testing.T) {
	const src = `\mathrm{kg\cdot m^2}`
	n := parseMath(src)
	if n == nil {
		t.Fatalf("expression fell back to source: %s", src)
	}
	var upright *mathExpr
	var findUpright func(*mathExpr)
	findUpright = func(x *mathExpr) {
		if x == nil {
			return
		}
		if x.kind == "mathrm" {
			upright = x
		}
		for _, c := range x.children {
			findUpright(c)
		}
		findUpright(x.sup)
		findUpright(x.sub)
	}
	findUpright(n)
	if upright == nil {
		t.Fatalf("%s has no mathrm node: %#v", src, n)
	}
	found := false
	var walk func(*mathExpr)
	walk = func(x *mathExpr) {
		if x == nil {
			return
		}
		if x.kind == "scripts" && x.sup != nil {
			found = true
		}
		for _, c := range x.children {
			walk(c)
		}
		walk(x.sup)
		walk(x.sub)
	}
	walk(upright)
	if !found {
		t.Fatalf("%s has no superscript node inside mathrm: %#v", src, upright)
	}
}
