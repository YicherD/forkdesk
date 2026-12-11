//go:build windows

package term

import (
	"strings"
	"testing"
	"time"
)

func TestCoordArg(t *testing.T) {
	if got := coordArg(0x1234, 0x5678); got != 0x56781234 {
		t.Fatalf("coordArg = 0x%x", got)
	}
}

func TestConPTYBackend(t *testing.T) {
	t.Logf("conpty backend: %q", conptyModule)
	if path, ok := bundledConptyPath(); ok && conptyModule != path {
		t.Fatalf("bundled %s was not loaded, backend=%q", path, conptyModule)
	}
}

func TestConPTYAcceptsInput(t *testing.T) {
	t.Setenv("FORKDESK_PTY_DIRECT", "1")
	s, err := Start("cmd.exe", t.TempDir(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Write([]byte("echo forkdesk-input-ok\r\n")); err != nil {
		t.Fatal(err)
	}
	results := make(chan string, 16)
	go func() {
		buf := make([]byte, 4096)
		var all strings.Builder
		for {
			n, err := s.Read(buf)
			all.Write(buf[:n])
			results <- all.String()
			if err != nil || s.Exited() {
				return
			}
		}
	}()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case text := <-results:
			if strings.Contains(text, "forkdesk-input-ok") {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for typed command output")
		}
	}
}

func TestConPTYRunsCommand(t *testing.T) {
	t.Setenv("FORKDESK_PTY_DIRECT", "1")
	s, err := Start(`cmd.exe /c echo forkdesk-pty-ok`, t.TempDir(), 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	type result struct{ text string }
	results := make(chan result, 16)
	go func() {
		buf := make([]byte, 4096)
		var all strings.Builder
		for {
			n, err := s.Read(buf)
			all.Write(buf[:n])
			results <- result{all.String()}
			if err != nil || s.Exited() {
				return
			}
		}
	}()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case r := <-results:
			if strings.Contains(r.text, "forkdesk-pty-ok") {
				return
			}
		case <-deadline:
			t.Fatal("timed out waiting for terminal output")
		}
	}
}
