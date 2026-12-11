//go:build windows

// Command forkdesk-pty is a console-subsystem helper launched inside a
// ConPTY. It replaces stdin with the real console device so full-screen TUIs
// detect a TTY, while stdout/stderr stay on the inherited ConPTY pipes so VT
// reaches the host. Building this as a GUI-subsystem binary breaks CONIN$.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32        = syscall.NewLazyDLL("kernel32.dll")
	procWriteConsoleIn = modKernel32.NewProc("WriteConsoleInputW")
	procSetConsoleWin  = modKernel32.NewProc("SetConsoleWindowInfo")
	procCtrlHandler    = modKernel32.NewProc("SetConsoleCtrlHandler")
)

// hearCtrlC restores Ctrl+C for the helper and the programs it starts. A GUI
// host launched in a new process group can inherit Ctrl+C as ignored, which
// would make every shell in the pane ignore it too (as in kakel).
func hearCtrlC() {
	r, _, _ := procCtrlHandler.Call(0, 0)
	if r == 0 {
		fmt.Fprintln(os.Stderr, "warning: could not restore Ctrl+C handling")
	}
}

const (
	keyEvent      = 0x0001
	leftCtrl      = 0x0008
	repeatKeyUp   = 0
	repeatKeyDown = 1
)

type keyEventRecord struct {
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

type inputRecord struct {
	EventType uint16
	Padding   uint16
	Event     keyEventRecord
}

type smallRect struct {
	Left, Top, Right, Bottom int16
}

// sendKey injects one key-down/key-up pair into the console input queue.
func sendKey(h windows.Handle, vk, scan, ch uint16, ctrl uint32) {
	var recs [2]inputRecord
	for i, down := range []int32{repeatKeyDown, repeatKeyUp} {
		uchar := ch
		repeat := uint16(1)
		if down == repeatKeyUp {
			// A real key-up carries no character and zero repeat count.
			// Keeping the character here makes conhost's line editor insert
			// the character twice and ignore backspace.
			uchar = 0
			repeat = 0
		}
		recs[i] = inputRecord{
			EventType: keyEvent,
			Event: keyEventRecord{
				KeyDown:         down,
				RepeatCount:     repeat,
				VirtualKeyCode:  vk,
				VirtualScanCode: scan,
				UnicodeChar:     uchar,
				ControlKeyState: ctrl,
			},
		}
	}
	var n uint32
	_, _, _ = procWriteConsoleIn.Call(uintptr(h), uintptr(unsafe.Pointer(&recs[0])), 2, uintptr(unsafe.Pointer(&n)), 0)
}

// forwardInput reads bytes from the inherited ConPTY input pipe and replays
// them as console key events, because CONIN$ does not receive ConPTY input.
func forwardInput(in windows.Handle, onDisconnect func()) {
	origIn, _ := windows.GetStdHandle(windows.STD_INPUT_HANDLE)
	buf := make([]byte, 256)
	wasCR := false
	pending := []byte(nil) // incomplete UTF-8 sequence across reads
	for {
		var n uint32
		if err := windows.ReadFile(origIn, buf, &n, nil); err != nil || n == 0 {
			// The host closed the ConPTY input pipe (window closed / session
			// restart). Kill the child so no orphan shell survives.
			onDisconnect()
			return
		}
		data := append(pending, buf[:n]...)
		pending = nil
		for len(data) > 0 {
			r, size := utf8.DecodeRune(data)
			if r == utf8.RuneError && size == 1 {
				// Incomplete multibyte sequence: keep it for the next read.
				pending = append(pending, data...)
				break
			}
			data = data[size:]
			switch {
			case r == '\r':
				sendKey(in, 0x0D, 0x1C, '\r', 0)
				wasCR = true
			case r == '\n':
				// CRLF is one Enter. The UI sends \r\n for cmd.exe; injecting
				// both bytes would submit two prompts.
				if !wasCR {
					sendKey(in, 0x0D, 0x1C, '\r', 0)
				}
				wasCR = false
			case r == '\t':
				wasCR = false
				sendKey(in, 0x09, 0x0F, '\t', 0)
			case r == '\b' || r == 0x7f:
				// Keel reports Backspace as DEL. CONIN$'s cooked line editor
				// needs VK_BACK *and* UnicodeChar='\b' to actually delete the
				// previous character from cmd.exe's input buffer.
				wasCR = false
				sendKey(in, 0x08, 0x0E, '\b', 0)
			case r == 0x03: // Ctrl+C
				wasCR = false
				sendKey(in, 0x43, 0x2D, 0, leftCtrl)
			case r == 0x1b: // Escape
				wasCR = false
				sendKey(in, 0x1B, 0x01, 0x1b, 0)
			default:
				wasCR = false
				if r >= 0x20 && r != 0x7f {
					// The rune is the resolved character (e.g. '!' for
					// Shift+1). Leave VK at 0 and put the character in
					// UnicodeChar so consumers read it regardless of layout.
					// Non-ASCII runes (Chinese etc.) arrive as UTF-8 from the
					// host and are decoded above.
					sendKey(in, 0, 0, uint16(r), 0)
				}
			}
		}
	}
}

// setWindowSize forces CONOUT$ to the size Forkdesk's terminal view uses.
// ConPTY's own size is set at creation, but some backends keep a larger
// default screen window, which makes full-screen TUIs render extra rows.
func setWindowSize(cols, rows int) {
	if cols < 1 || rows < 1 {
		return
	}
	out, err := windows.CreateFile(windows.StringToUTF16Ptr("CONOUT$"),
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(out)
	r := smallRect{Left: 0, Top: 0, Right: int16(cols - 1), Bottom: int16(rows - 1)}
	_, _, _ = procSetConsoleWin.Call(uintptr(out), 1, uintptr(unsafe.Pointer(&r)))
}

func envInt(name string) int {
	n, _ := strconv.Atoi(os.Getenv(name))
	return n
}

// watchSize polls the size file the host writes on ResizePseudoConsole and
// reapplies it to CONOUT$. Without this the console window stays at the
// initial size and full-screen TUIs never redraw on terminal panel resize.
func watchSize(path string) {
	if path == "" {
		return
	}
	last := ""
	for {
		b, err := os.ReadFile(path)
		if err == nil {
			text := string(b)
			if text != last {
				last = text
				parts := strings.SplitN(text, ",", 2)
				if len(parts) == 2 {
					cols, e1 := strconv.Atoi(parts[0])
					rows, e2 := strconv.Atoi(parts[1])
					if e1 == nil && e2 == nil {
						setWindowSize(cols, rows)
					}
				}
			}
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func main() {
	if len(os.Args) < 2 {
		os.Exit(1)
	}
	hearCtrlC()
	// msys/Cygwin shells (Git Bash) cannot read CONIN$; they need the inherited
	// ConPTY pipe as stdin. Native shells and full-screen TUIs need CONIN$.
	name := strings.ToLower(filepath.Base(os.Args[1]))
	msysShell := strings.Contains(name, "bash") || name == "sh" || strings.Contains(name, "zsh") || strings.Contains(name, "mintty")
	if msysShell {
		cmd := exec.Command(os.Args[1], os.Args[2:]...)
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
					os.Exit(ws.ExitStatus())
				}
			}
			os.Exit(1)
		}
		return
	}
	// Switch the console to UTF-8 so cmd.exe reads and writes UTF-8 instead
	// of the system ANSI/OEM code page (GBK on Chinese Windows). Without
	// this, typed Chinese bytes are misread and command output is garbled.
	_ = windows.SetConsoleCP(65001)
	_ = windows.SetConsoleOutputCP(65001)

	// The handle must be inheritable: msys/Cygwin runtimes (Git Bash) dup it,
	// and a non-inheritable CONIN$ makes bash fail with "Bad file descriptor".
	sa := &windows.SecurityAttributes{
		Length:        uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		InheritHandle: 1,
	}
	// Two handles: a read-only CONIN$ for the child's stdin (native shells
	// and TUIs need a real console so GetConsoleMode/raw mode works; msys
	// runtimes dup this handle and reject GENERIC_WRITE), and a write handle
	// for injecting key events into the console input queue.
	inStdin, err := windows.CreateFile(windows.StringToUTF16Ptr("CONIN$"),
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		sa, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		os.Exit(1)
	}
	defer windows.CloseHandle(inStdin)
	inKeys, err := windows.CreateFile(windows.StringToUTF16Ptr("CONIN$"),
		windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		sa, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		os.Exit(1)
	}
	defer windows.CloseHandle(inKeys)

	setWindowSize(envInt("FORKDESK_PTY_COLS"), envInt("FORKDESK_PTY_ROWS"))
	go watchSize(os.Getenv("FORKDESK_PTY_SIZEFILE"))

	cmd := exec.Command(os.Args[1], os.Args[2:]...)
	cmd.Stdin = os.NewFile(uintptr(inStdin), "stdin")
	// os.Stdout/os.Stderr wrap the inherited ConPTY pipes. Never replace them
	// or enable VT here: writes to CONOUT$ do not reach the host pipe.
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		os.Exit(1)
	}
	// CONIN$ does not receive ConPTY input bytes; replay them as key events.
	go forwardInput(inKeys, func() { _ = cmd.Process.Kill() })
	err = cmd.Wait()
	if err == nil {
		return
	}
	if ee, ok := err.(*exec.ExitError); ok {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok {
			os.Exit(ws.ExitStatus())
		}
	}
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
