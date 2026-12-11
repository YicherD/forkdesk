// Package keelpx normalizes Keel pointer coordinates to device pixels.
//
// Keel's el.DragEvent exposes dp (it divides ev.Position by PxPerDp), while
// raw pointer.Event positions, text glyph rectangles and el.VisitWidgets
// rectangles are all device pixels. Mixing the two during a drag makes the
// live selection highlight off by the display scale factor. Convert once,
// at the event boundary, and keep the rest of the selection code in px.
package keelpx

import (
	"image"
	"math"

	"github.com/dyike/keel/ui/el"
)

// Scale returns a safe PxPerDp value: missing metrics default to 1.
func Scale(scale float32) float32 {
	if scale > 0 {
		return scale
	}
	return 1
}

// FromDrag converts a Keel el.DragEvent (dp, relative to the element) to
// device pixels. The returned point is in the same space as pointer.Event.
func FromDrag(e el.DragEvent, scale float32) image.Point {
	s := float64(Scale(scale))
	return image.Pt(
		int(math.Round(float64(e.X)*s)),
		int(math.Round(float64(e.Y)*s)),
	)
}

// Size converts a dp size to device pixels, rounded.
func Size(w, h float32, scale float32) image.Point {
	s := float64(Scale(scale))
	return image.Pt(
		int(math.Round(float64(w)*s)),
		int(math.Round(float64(h)*s)),
	)
}

// Dp rounds a dp value to device pixels.
func Dp(v float32, scale float32) int {
	return int(math.Round(float64(v) * float64(Scale(scale))))
}
