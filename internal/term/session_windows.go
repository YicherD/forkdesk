//go:build windows

package term

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32        = syscall.NewLazyDLL("kernel32.dll")
	procCreateProcessW = modKernel32.NewProc("CreateProcessW")
	procCreatePC       = modKernel32.NewProc("CreatePseudoConsole")
	procResizePC       = modKernel32.NewProc("ResizePseudoConsole")
	procClosePC        = modKernel32.NewProc("ClosePseudoConsole")

	// conptyModule is set when a bundled conpty.dll with all three exports is
	// found. Otherwise the system kernel32 implementation is used.
	conptyModule string
)

// bundledConptyPath looks beside the executable, one directory above it, and
// the same two locations relative to the current directory. The workspace
// root is a common place to drop conpty.dll.
func bundledConptyPath() (string, bool) {
	var dirs []string
	add := func(start string) {
		dir := start
		for i := 0; i < 4 && dir != ""; i++ {
			dirs = append(dirs, dir)
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	if exe, err := os.Executable(); err == nil {
		add(filepath.Dir(exe))
	}
	if cwd, err := os.Getwd(); err == nil {
		add(cwd)
	}
	for _, dir := range dirs {
		p := filepath.Join(dir, "conpty.dll")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, true
		}
	}
	return "", false
}

func init() {
	path, ok := bundledConptyPath()
	if !ok {
		return
	}
	mod := syscall.NewLazyDLL(path)
	create := mod.NewProc("CreatePseudoConsole")
	resize := mod.NewProc("ResizePseudoConsole")
	closePC := mod.NewProc("ClosePseudoConsole")
	if create.Find() == nil && resize.Find() == nil && closePC.Find() == nil {
		procCreatePC, procResizePC, procClosePC = create, resize, closePC
		conptyModule = path
	}
}

func coordArg(cols, rows int) uintptr {
	return uintptr((uint32(uint16(rows)) << 16) | uint32(uint16(cols)))
}

// Session is one shell process attached to a Windows pseudo console.
type Session struct {
	pc                windows.Handle
	inRead, inWrite   windows.Handle
	outRead, outWrite windows.Handle
	process           windows.Handle
	sizeFile          string
	closeOnce         sync.Once
	writeMu           sync.Mutex
}

// writeSizeFile records the current size so the helper can apply it to
// CONOUT$ and make full-screen TUIs receive a console resize event.
func (s *Session) writeSizeFile(cols, rows int) {
	if s.sizeFile == "" {
		return
	}
	_ = os.WriteFile(s.sizeFile, []byte(strconv.Itoa(cols)+","+strconv.Itoa(rows)), 0644)
}

// makeEnvBlock builds a double-NUL terminated UTF-16 environment block.
func makeEnvBlock(env []string) (*uint16, error) {
	// CreateProcess requires a case-insensitively sorted environment block.
	sort.Slice(env, func(i, j int) bool { return strings.ToUpper(env[i]) < strings.ToUpper(env[j]) })
	var out []uint16
	for _, kv := range env {
		part, err := windows.UTF16FromString(kv)
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	out = append(out, 0)
	return &out[0], nil
}

// Start launches shell (program plus arguments) with cwd as its working
// directory and an initial terminal size.
func Start(shell, cwd string, cols, rows int) (*Session, error) {
	parts := Split(shell)
	if len(parts) == 0 {
		return nil, fmt.Errorf("empty shell command")
	}
	// Run the shell through the console-subsystem helper inside the pseudo
	// console. It gives the child a real CONIN$ (GetConsoleMode succeeds, so
	// TUIs enter raw mode) while stdout/stderr stay on the ConPTY pipes. The
	// helper must be a separate console exe: a GUI exe cannot open CONIN$.
	// Tests opt out with FORKDESK_PTY_DIRECT since the test binary has no
	// helper beside it.
	launch := parts
	if os.Getenv("FORKDESK_PTY_DIRECT") == "" {
		if exe, err := os.Executable(); err == nil {
			helper := filepath.Join(filepath.Dir(exe), "forkdesk-pty.exe")
			if _, err := os.Stat(helper); err == nil {
				launch = append([]string{helper}, parts...)
			}
		}
	}
	if cols < 1 {
		cols = 80
	}
	if rows < 1 {
		rows = 24
	}
	s := &Session{}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), InheritHandle: 1}
	if err := windows.CreatePipe(&s.inRead, &s.inWrite, sa, 0); err != nil {
		return nil, fmt.Errorf("create input pipe: %w", err)
	}
	if err := windows.CreatePipe(&s.outRead, &s.outWrite, sa, 0); err != nil {
		windows.CloseHandle(s.inRead)
		windows.CloseHandle(s.inWrite)
		return nil, fmt.Errorf("create output pipe: %w", err)
	}
	hr, _, _ := procCreatePC.Call(coordArg(cols, rows), uintptr(s.inRead), uintptr(s.outWrite), 0, uintptr(unsafe.Pointer(&s.pc)))
	if hr != 0 {
		s.Close()
		return nil, fmt.Errorf("CreatePseudoConsole: HRESULT 0x%x", hr)
	}
	// Some ConPTY backends ignore the creation size and default to 120x30.
	// Apply it explicitly so full-screen TUIs do not render extra rows.
	_, _, _ = procResizePC.Call(uintptr(s.pc), coordArg(cols, rows))

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("attribute list: %w", err)
	}
	defer attrs.Delete()
	pc := s.pc
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, unsafe.Pointer(&pc), unsafe.Sizeof(pc)); err != nil {
		s.Close()
		return nil, fmt.Errorf("attach pseudo console: %w", err)
	}

	si := windows.StartupInfoEx{}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = s.inRead, s.outWrite, s.outWrite
	si.ProcThreadAttributeList = attrs.List()

	cmd := Quote(launch[0])
	for _, arg := range launch[1:] {
		cmd += " " + Quote(arg)
	}
	cmdLine, err := windows.UTF16PtrFromString(cmd)
	if err != nil {
		s.Close()
		return nil, err
	}
	var cwdPtr *uint16
	if cwd != "" {
		cwdPtr, err = windows.UTF16PtrFromString(cwd)
		if err != nil {
			s.Close()
			return nil, err
		}
	}
	// A size file lets the helper mirror ResizePseudoConsole to CONOUT$, so
	// full-screen TUIs get a console resize event and redraw their status bar.
	sizeFile := filepath.Join(os.TempDir(), fmt.Sprintf("forkdesk-pty-%d-%d.size", os.Getpid(), time.Now().UnixNano()))
	s.sizeFile = sizeFile
	s.writeSizeFile(cols, rows)

	// GUI processes have no TERM on Windows; Git Bash needs it to draw a prompt.
	env := append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=Forkdesk",
		fmt.Sprintf("FORKDESK_PTY_COLS=%d", cols), fmt.Sprintf("FORKDESK_PTY_ROWS=%d", rows),
		"FORKDESK_PTY_SIZEFILE="+sizeFile)
	envBlock, err := makeEnvBlock(env)
	if err != nil {
		s.Close()
		return nil, err
	}
	var info windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NO_WINDOW)
	ret, _, callErr := syscall.SyscallN(procCreateProcessW.Addr(),
		0,
		uintptr(unsafe.Pointer(cmdLine)),
		0, 0,
		1,
		uintptr(flags),
		uintptr(unsafe.Pointer(envBlock)),
		uintptr(unsafe.Pointer(cwdPtr)),
		uintptr(unsafe.Pointer(&si)),
		uintptr(unsafe.Pointer(&info)),
	)
	if ret == 0 {
		s.Close()
		return nil, fmt.Errorf("start %q: %w", shell, callErr)
	}
	s.process = info.Process
	windows.CloseHandle(info.Thread)
	// The pseudo console owns its pipe ends now; closing the parent copies
	// lets readers observe EOF when the shell exits.
	windows.CloseHandle(s.inRead)
	s.inRead = 0
	windows.CloseHandle(s.outWrite)
	s.outWrite = 0
	return s, nil
}

// Read receives terminal output. It blocks until data arrives or the session
// ends, so callers must use a goroutine.
func (s *Session) Read(p []byte) (int, error) {
	var n uint32
	if err := windows.ReadFile(s.outRead, p, &n, nil); err != nil {
		if err == windows.ERROR_BROKEN_PIPE || err == windows.ERROR_PIPE_NOT_CONNECTED {
			return int(n), io.EOF
		}
		return int(n), err
	}
	if n == 0 {
		return 0, io.EOF
	}
	return int(n), nil
}

// Write sends keystrokes to the shell.
func (s *Session) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var n uint32
	if err := windows.WriteFile(s.inWrite, p, &n, nil); err != nil {
		return int(n), err
	}
	return int(n), nil
}

// Exited reports whether the shell process has terminated. ConPTY keeps its
// output pipe open after exit, so callers must poll this instead of waiting for
// an EOF from Read.
func (s *Session) Exited() bool {
	code, err := s.ExitCode()
	return err != nil || code != 259 // STILL_ACTIVE
}

// ExitCode reports the process exit code, or an error while it is running.
func (s *Session) ExitCode() (uint32, error) {
	if s.process == 0 {
		return 0, nil
	}
	var code uint32
	if err := windows.GetExitCodeProcess(s.process, &code); err != nil {
		return 0, err
	}
	return code, nil
}

// Resize changes the pseudo console size.
func (s *Session) Resize(cols, rows int) error {
	if cols < 1 || rows < 1 {
		return nil
	}
	hr, _, _ := procResizePC.Call(uintptr(s.pc), coordArg(cols, rows))
	if hr != 0 {
		return fmt.Errorf("ResizePseudoConsole: HRESULT 0x%x", hr)
	}
	s.writeSizeFile(cols, rows)
	return nil
}

// Close terminates the process and releases all handles. It is idempotent.
func (s *Session) Close() {
	s.closeOnce.Do(func() {
		if s.sizeFile != "" {
			_ = os.Remove(s.sizeFile)
			s.sizeFile = ""
		}
		if s.process != 0 {
			// The helper spawns the real shell as its child. TerminateProcess
			// only kills the helper, so kill the whole tree by PID; nested job
			// objects are often unavailable and the ConPTY pipe stays open.
			pid, _ := windows.GetProcessId(s.process)
			if pid != 0 {
				// taskkill is a console program; without CREATE_NO_WINDOW a
				// GUI host makes Windows flash a console window on shutdown.
				kill := exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(pid))
				kill.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
				_ = kill.Run()
			}
			windows.TerminateProcess(s.process, 1)
			windows.CloseHandle(s.process)
			s.process = 0
		}
		if s.pc != 0 {
			procClosePC.Call(uintptr(s.pc))
			s.pc = 0
		}
		for _, h := range []windows.Handle{s.inRead, s.inWrite, s.outRead, s.outWrite} {
			if h != 0 {
				windows.CloseHandle(h)
			}
		}
	})
}
