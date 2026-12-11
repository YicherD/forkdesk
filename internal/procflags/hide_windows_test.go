//go:build windows

package procflags

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestHideWindow(t *testing.T) {
	cmd := exec.Command("cmd.exe")
	HideWindow(cmd)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatal("CREATE_NO_WINDOW not set")
	}
}
