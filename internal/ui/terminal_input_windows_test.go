//go:build windows

package ui

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/window"

	"forkdesk/internal/state"
	"forkdesk/internal/workspace"
)

func TestTerminalToolbarToggleFocusesTerminal(t *testing.T) {
	t.Setenv("FORKDESK_PTY_DIRECT", "1")
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root, Shell: "cmd.exe"}, ws, st, state.WorkspaceState{})
	a.terminal.Start()
	defer a.terminal.Stop()

	h := window.OpenHeadless(window.Options{Content: el.Root(a)})
	defer h.Close()
	h.Render()

	a.togglePanel(termPanelID) // hide
	h.Render()
	a.togglePanel(termPanelID) // show, should focus
	h.Render()
	if err := h.Type("echo forkdesk-toggle-focus-ok"); err != nil {
		t.Fatalf("type: %v", err)
	}
	if err := h.Press("enter"); err != nil {
		t.Fatalf("enter: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.Render()
		if strings.Contains(a.terminal.view.Text(), "forkdesk-toggle-focus-ok") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("terminal did not accept input after toolbar toggle")
}

func TestTerminalEchoesWhileTyping(t *testing.T) {
	t.Setenv("FORKDESK_PTY_DIRECT", "1")
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root, Shell: "cmd.exe"}, ws, st, state.WorkspaceState{})
	a.terminal.Start()
	defer a.terminal.Stop()

	h := window.OpenHeadless(window.Options{Content: el.Root(a)})
	defer h.Close()
	h.Render()
	if err := h.Click("终端会话"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !a.terminal.output.Load() {
		h.Render()
		time.Sleep(20 * time.Millisecond)
	}
	if err := h.Type("dir"); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		h.Render()
		if strings.Contains(a.terminal.view.Text(), ">dir") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(a.terminal.view.Text(), ">dir") {
		t.Fatalf("typed text not echoed: %q", a.terminal.view.Text())
	}
	if err := h.Press("enter"); err != nil {
		t.Fatal(err)
	}
	for time.Now().Before(deadline) {
		h.Render()
		if strings.Contains(a.terminal.view.Text(), "<DIR>") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if strings.Contains(a.terminal.view.Text(), "dirdir") {
		t.Fatalf("duplicate echo: %q", a.terminal.view.Text())
	}
}

func TestTerminalCtrlCRestartsFullScreenProgram(t *testing.T) {
	t.Setenv("FORKDESK_PTY_DIRECT", "1")
	if _, err := exec.LookPath("micro"); err != nil {
		t.Skip("micro is not installed")
	}
	// Use the system temp dir: a stuck child process may keep it open.
	root := os.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root, Shell: "cmd.exe"}, ws, st, state.WorkspaceState{})
	a.terminal.Start()
	defer a.terminal.Stop()
	// A stuck micro child can inherit the test process pipe; clean it up so
	// go test does not wait a minute for I/O to close.
	defer func() { _ = exec.Command("taskkill", "/F", "/IM", "micro.exe").Run() }()

	h := window.OpenHeadless(window.Options{Content: el.Root(a)})
	defer h.Close()
	h.Render()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !a.terminal.output.Load() {
		h.Render()
		time.Sleep(20 * time.Millisecond)
	}
	if !a.terminal.output.Load() {
		t.Fatal("shell produced no output")
	}
	a.terminal.input <- []byte("micro\r\n")
	time.Sleep(500 * time.Millisecond)
	if !a.terminal.cmdPending.Load() {
		t.Fatalf("command not marked pending: %q", a.terminal.view.Text())
	}

	a.terminal.mu.Lock()
	before := a.terminal.gen
	a.terminal.mu.Unlock()
	a.terminal.input <- []byte{0x03}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.Render()
		a.terminal.mu.Lock()
		gen := a.terminal.gen
		a.terminal.mu.Unlock()
		if gen > before && !a.terminal.cmdPending.Load() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("Ctrl+C did not restart the shell after a hanging command")
}

func TestTerminalPanelAcceptsTypedInput(t *testing.T) {
	t.Setenv("FORKDESK_PTY_DIRECT", "1")
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(Config{Workspace: root, Shell: "cmd.exe"}, ws, st, state.WorkspaceState{})
	a.terminal.Start()
	defer a.terminal.Stop()

	h := window.OpenHeadless(window.Options{Content: el.Root(a)})
	defer h.Close()
	h.Render()

	if err := h.Click("终端会话"); err != nil {
		t.Fatalf("click terminal: %v", err)
	}
	h.Render()
	if err := h.Type("echo forkdesk-ui-input-ok"); err != nil {
		t.Fatalf("type: %v", err)
	}
	if err := h.Press("enter"); err != nil {
		t.Fatalf("enter: %v", err)
	}

	if a.terminal.session() == nil {
		t.Fatal("no terminal session")
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		h.Render()
		if strings.Contains(a.terminal.view.Text(), "forkdesk-ui-input-ok") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("typed command never appeared in terminal output")
}
