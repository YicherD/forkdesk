package app

import (
	"os"
	"strings"
	"testing"
)

// TestNoLegacySetCapture guards the Windows DPI drag fix: WM_POINTERDOWN must
// rely on Windows' implicit pointer capture. Calling legacy SetCapture switches
// subsequent movement to WM_MOUSEMOVE, which this driver does not handle, so
// live drag selection loses updates on scaled displays.
func TestNoLegacySetCapture(t *testing.T) {
	src, err := os.ReadFile("os_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, call := range []string{"windows.SetCapture(", "windows.ReleaseCapture("} {
		if strings.Contains(string(src), call) {
			t.Fatalf("os_windows.go must not contain %s; it breaks pointer drag updates", call)
		}
	}
}
