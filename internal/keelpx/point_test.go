package keelpx

import (
	"image"
	"testing"

	"github.com/dyike/keel/ui/el"
)

func TestFromDragMatchesRawPointerPixels(t *testing.T) {
	// Keel's DragEvent stores dp; the same physical drag at 150% scaling is
	// (150, 90) px, which is (100, 60) dp.
	e := el.DragEvent{X: 100, Y: 60, W: 200, H: 120}
	tests := []struct {
		scale float32
		want  image.Point
	}{
		{1, image.Pt(100, 60)},
		{1.25, image.Pt(125, 75)},
		{1.5, image.Pt(150, 90)},
		{2, image.Pt(200, 120)},
		{0, image.Pt(100, 60)}, // missing metric falls back to 1
	}
	for _, tt := range tests {
		got := FromDrag(e, tt.scale)
		if got != tt.want {
			t.Errorf("scale %v: FromDrag = %v, want %v", tt.scale, got, tt.want)
		}
	}
}

func TestSizeAndDp(t *testing.T) {
	if got := Size(200, 120, 1.5); got != image.Pt(300, 180) {
		t.Errorf("Size = %v", got)
	}
	if got := Dp(24, 2); got != 48 {
		t.Errorf("Dp = %d", got)
	}
	if got := Dp(24, 0); got != 24 {
		t.Errorf("Dp fallback = %d", got)
	}
}
