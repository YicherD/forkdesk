package ui

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dyike/keel/ui/core"
	"github.com/dyike/keel/ui/el"
	"github.com/dyike/keel/ui/kit"

	"forkdesk/internal/cmdline"
	"forkdesk/internal/config"
	"forkdesk/internal/term"
)

// terminalPanel pairs Keel's ANSI view with a ConPTY-backed shell session.
// The view is set up like keel's terminal example: a named view with an
// explicit height, with OnData forwarding keystrokes to the real process.
type terminalPanel struct {
	view   *kit.TerminalView
	shell  string
	cwd    string
	status string

	mu         sync.Mutex
	sess       *term.Session
	gen        uint64
	input      chan []byte
	raw        atomic.Bool // a full-screen program owns the screen
	output     atomic.Bool
	cmdPending atomic.Bool // Enter was sent and no prompt has arrived since
	enter      []byte

	echoMu      sync.Mutex
	echoBuf     []byte // text echoed locally, to suppress ConPTY's later copy
	enterEchoed bool   // a local Enter newline was drawn; strip PTY's copy
}

// echoLocal renders typed characters immediately. With the ConPTY helper,
// cmd.exe's line editor echoes to CONOUT$, which does not reach the host pipe,
// so Forkdesk must draw the whole line itself: characters, Enter and Backspace.
func (t *terminalPanel) echoLocal(data []byte) {
	if t.raw.Load() || !t.output.Load() || len(data) == 0 {
		return
	}
	// Normalize Keel's DEL to backspace before deciding.
	b := data[0]
	if len(data) == 1 && (b == 0x7f || b == 0x08) {
		t.echoMu.Lock()
		empty := len(t.echoBuf) == 0
		if !empty {
			t.echoBuf = t.echoBuf[:len(t.echoBuf)-1]
		}
		t.echoMu.Unlock()
		// At the start of a line there is nothing of ours to erase. Writing
		// "\b \b" there would overwrite the last character of the shell prompt.
		if empty {
			return
		}
		core.Update(func() { t.view.WriteString("\b \b") })
		return
	}
	// Keel may deliver Enter as "\r" or "\r\n". Draw one newline locally.
	onlyEnter := true
	for _, c := range data {
		if c != '\r' && c != '\n' {
			onlyEnter = false
			break
		}
	}
	if onlyEnter {
		t.echoMu.Lock()
		t.echoBuf = t.echoBuf[:0]
		t.enterEchoed = true
		t.echoMu.Unlock()
		core.Update(func() { t.view.WriteString("\r\n") })
		return
	}
	for _, c := range data {
		if c < 0x20 || c == 0x7f {
			return
		}
	}
	t.echoMu.Lock()
	t.echoBuf = append(t.echoBuf, data...)
	t.echoMu.Unlock()
	core.Update(func() { t.view.WriteString(string(data)) })
}

// stripEcho removes the locally echoed text from the first PTY chunk that
// carries it, so the line is not drawn twice.
func (t *terminalPanel) stripEcho(data []byte) []byte {
	t.echoMu.Lock()
	defer t.echoMu.Unlock()
	if t.enterEchoed {
		// The PTY echoes "\r\n" for the Enter we already drew locally. Drop
		// the leading newline prefix so the prompt does not get a blank line.
		data = bytes.TrimPrefix(data, []byte("\r\n"))
		data = bytes.TrimPrefix(data, []byte("\n"))
		t.enterEchoed = false
	}
	if len(t.echoBuf) == 0 {
		return data
	}
	i := bytes.Index(data, t.echoBuf)
	if i < 0 {
		return data
	}
	out := make([]byte, 0, len(data)-len(t.echoBuf))
	out = append(out, data[:i]...)
	out = append(out, data[i+len(t.echoBuf):]...)
	t.echoBuf = t.echoBuf[:0]
	return out
}

// termModes tracks the DEC private modes a program sets with DECSET/DECRST.
// Keel's kit.Terminal already consumes these for its own arrow/paste/mouse
// handling; this copy drives Forkdesk's input encoding (Enter, Backspace and
// Ctrl+C recovery). ConPTY can split an escape sequence across reads, so
// incomplete tails are carried into the next chunk.
type termModes struct {
	alt       bool
	appCursor bool
	bracketed bool
	mouse     bool
	focus     bool
	tail      []byte
}

func (m *termModes) feed(data []byte) {
	buf := make([]byte, 0, len(m.tail)+len(data))
	buf = append(buf, m.tail...)
	buf = append(buf, data...)
	lastEsc := -1
	for i := 0; i < len(buf); {
		if buf[i] != 0x1b {
			i++
			continue
		}
		if n, set, params, ok := parseDecSet(buf[i:]); ok {
			for _, p := range params {
				switch p {
				case 1:
					m.appCursor = set
				case 47, 1049:
					m.alt = set
				case 2004:
					m.bracketed = set
				case 1000, 1002, 1003, 1006, 1015:
					m.mouse = set
				case 1004:
					m.focus = set
				}
			}
			i += n
			lastEsc = -1
			continue
		}
		lastEsc = i
		i++
	}
	if lastEsc >= 0 {
		m.tail = append(m.tail[:0], buf[lastEsc:]...)
	} else {
		m.tail = m.tail[:0]
	}
}

// parseDecSet parses ESC [ ? <numbers(;)> h|l at the start of b.
func parseDecSet(b []byte) (n int, set bool, params []int, ok bool) {
	if len(b) < 4 || b[0] != 0x1b || b[1] != '[' || b[2] != '?' {
		return 0, false, nil, false
	}
	i := 3
	value := 0
	digits := false
	for i < len(b) {
		c := b[i]
		if c >= '0' && c <= '9' {
			value = value*10 + int(c-'0')
			digits = true
			i++
			continue
		}
		if c == ';' && digits {
			params = append(params, value)
			value, digits = 0, false
			i++
			continue
		}
		if (c == 'h' || c == 'l') && digits {
			params = append(params, value)
			return i + 1, c == 'h', params, true
		}
		return 0, false, nil, false
	}
	return 0, false, nil, false
}

// resolveCommand finds a program given by bare name, including one placed next
// to Forkdesk.exe (the shell's cwd is the workspace, not the app directory).
func resolveCommand(name string, extra ...string) string {
	if name == "" {
		return ""
	}
	if strings.ContainsAny(name, `/\`) {
		return name
	}
	exe, err := os.Executable()
	if err == nil {
		p := filepath.Join(filepath.Dir(exe), name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	for _, p := range extra {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	if _, err := exec.LookPath(name); err == nil {
		return name
	}
	return name
}

// interactiveShell makes sure Git Bash starts interactively; with pipe std
// handles it otherwise shows no prompt and does not echo typed commands.
func interactiveShell(command string) string {
	parts := cmdline.Split(command)
	if len(parts) == 0 {
		return command
	}
	base := strings.ToLower(filepath.Base(parts[0]))
	if !strings.Contains(base, "bash") {
		return command
	}
	for _, arg := range parts[1:] {
		if arg == "-i" || strings.Contains(arg, "interactive") {
			return command
		}
	}
	parts = append([]string{parts[0], "-i"}, parts[1:]...)
	for i := range parts {
		parts[i] = cmdline.Quote(parts[i])
	}
	return strings.Join(parts, " ")
}

func resolveShell(command string) string {
	parts := cmdline.Split(command)
	if len(parts) == 0 {
		return command
	}
	parts[0] = resolveCommand(parts[0],
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files (x86)\Git\usr\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
	)
	return strings.Join(parts, " ")
}

func newTerminalPanel(shell, cwd string) *terminalPanel {
	if shell == "" {
		shell = config.DefaultShell()
	}
	shell = interactiveShell(resolveShell(shell))
	enter := []byte("\r\n")
	if parts := cmdline.Split(shell); len(parts) > 0 && strings.Contains(strings.ToLower(filepath.Base(parts[0])), "bash") {
		// Bash treats the LF as a second empty command; CR alone submits.
		enter = []byte("\r")
	}
	t := &terminalPanel{shell: shell, cwd: cwd, input: make(chan []byte, 64), enter: enter}
	t.view = kit.Terminal().Name("终端会话").Fill().Scrollback(4000).
		OnData(func(data string) {
			select {
			case t.input <- []byte(data):
			default:
			}
		}).
		OnResize(func(cols, rows int) {
			if s := t.session(); s != nil {
				_ = s.Resize(cols, rows)
			}
		})
	go t.writeLoop()
	return t
}

func (t *terminalPanel) session() *term.Session {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.sess
}

// Start (re)launches the shell. It must run under the frame lock.
func (t *terminalPanel) Start() {
	cols, rows := t.view.Size()
	s, err := term.Start(t.shell, t.cwd, cols, rows)
	t.mu.Lock()
	t.gen++
	gen := t.gen
	old := t.sess
	t.sess = s
	t.mu.Unlock()
	if old != nil {
		old.Close()
	}
	t.raw.Store(false)
	t.output.Store(false)
	t.cmdPending.Store(false)
	t.echoMu.Lock()
	t.echoBuf = t.echoBuf[:0]
	t.echoMu.Unlock()
	t.view.Reset()
	if err != nil {
		t.status = err.Error()
		t.view.WriteString("\r\n无法启动终端：" + err.Error() + "\r\n")
		return
	}
	t.status = "已启动：" + t.shell
	time.AfterFunc(1500*time.Millisecond, func() {
		core.Update(func() {
			t.mu.Lock()
			current := t.gen == gen
			t.mu.Unlock()
			if current && !t.output.Load() {
				code, _ := s.ExitCode()
				t.view.WriteString("\r\n[终端：" + t.shell + "；状态：" + t.status +
					"；退出码：" + fmt.Sprint(code) + "。若没有提示符，请直接输入命令]\r\n")
			}
		})
	})
	go t.readLoop(s, gen)
}

// endsWithPrompt reports whether the chunk ends on a shell prompt line.
func endsWithPrompt(data []byte) bool {
	text := strings.TrimRight(string(data), "\r\n\t ")
	if text == "" {
		return false
	}
	lines := strings.Split(text, "\n")
	last := strings.TrimRight(lines[len(lines)-1], "\r\t ")
	return strings.HasSuffix(last, ">") || strings.HasSuffix(last, "$") || strings.HasSuffix(last, "#")
}

func (t *terminalPanel) readLoop(s *term.Session, gen uint64) {
	modes := termModes{}
	buf := make([]byte, 8192)
	for {
		n, err := s.Read(buf)
		if n > 0 {
			t.output.Store(true)
			rawData := append([]byte(nil), buf[:n]...)
			// A prompt at the end of a chunk means the command finished. A
			// typed command echo (">micro") must not clear this flag.
			if endsWithPrompt(rawData) {
				t.cmdPending.Store(false)
				t.echoMu.Lock()
				t.echoBuf = t.echoBuf[:0]
				t.echoMu.Unlock()
			}
			modes.feed(rawData)
			t.raw.Store(modes.alt)
			data := t.stripEcho(rawData)
			// Windows console output often uses bare LF; Keel's model treats
			// LF as line-feed only (no column reset), which produces a staircase.
			data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
			data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))
			core.Update(func() {
				t.mu.Lock()
				current := t.gen == gen
				t.mu.Unlock()
				if current {
					_, _ = t.view.Write(data)
				}
			})
		}
		if err != nil || s.Exited() {
			core.Update(func() {
				t.mu.Lock()
				current := t.gen == gen
				t.mu.Unlock()
				if current {
					t.status = "进程已退出"
					t.view.WriteString("\r\n[进程已退出]\r\n")
				}
			})
			return
		}
	}
}

// normalizeInput adapts Keel's key events to the ConPTY input expectations.
func normalizeInput(data []byte, raw bool, enter []byte) []byte {
	if raw {
		if bytes.Equal(data, []byte("\r\n")) {
			return []byte("\r")
		}
		return data
	}
	if bytes.Equal(data, []byte("\r")) {
		return enter
	}
	// Keel reports Backspace as DEL, but the Windows line editor wants BS.
	if bytes.Equal(data, []byte{0x7f}) {
		return []byte{0x08}
	}
	return data
}

func (t *terminalPanel) writeLoop() {
	for data := range t.input {
		if bytes.Equal(data, []byte{0x03}) && (t.raw.Load() || t.cmdPending.Load()) {
			// A full-screen program or a command with no output is stuck:
			// Ctrl+C restarts the shell to recover.
			t.echoMu.Lock()
			t.echoBuf = t.echoBuf[:0]
			t.echoMu.Unlock()
			core.Update(func() { t.Stop(); t.Start() })
			continue
		}
		t.echoLocal(data)
		if !t.raw.Load() && strings.ContainsAny(string(data), "\r\n") {
			t.cmdPending.Store(true)
		}
		data = normalizeInput(data, t.raw.Load(), t.enter)
		if s := t.session(); s != nil {
			if _, err := s.Write(data); err != nil {
				core.Update(func() { t.status = "写入失败：" + err.Error() })
			}
		}
	}
}

// Stop terminates the session; call from the frame lock on shutdown.
func (t *terminalPanel) Stop() {
	t.mu.Lock()
	s := t.sess
	t.sess = nil
	t.gen++
	t.mu.Unlock()
	if s != nil {
		s.Close()
	}
}

// Render fills the dock panel with the ANSI terminal view.
func (t *terminalPanel) Render(cx *el.Context) el.Element {
	return el.Div().Flex(1).MinH(el.Dp(0)).Child(t.view.Render(cx))
}
