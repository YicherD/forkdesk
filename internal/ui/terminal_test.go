package ui

import "testing"

func TestInteractiveShell(t *testing.T) {
	if got := interactiveShell(`C:\Git\usr\bin\bash.exe`); got != `C:\Git\usr\bin\bash.exe -i` {
		t.Fatalf("interactiveShell = %q", got)
	}
	if got := interactiveShell(`C:\Git\usr\bin\bash.exe -i`); got != `C:\Git\usr\bin\bash.exe -i` {
		t.Fatalf("already interactive changed: %q", got)
	}
}

func TestEndsWithPrompt(t *testing.T) {
	if !endsWithPrompt([]byte("C:\\work>")) || !endsWithPrompt([]byte("user@host:~$ \r\n")) {
		t.Fatal("prompt not detected")
	}
	if endsWithPrompt([]byte("C:\\work>dir\r\n")) || endsWithPrompt([]byte("hello\r\n")) {
		t.Fatal("command echo or output mistaken for a prompt")
	}
}

func TestTermModesFeed(t *testing.T) {
	m := termModes{}
	m.feed([]byte("prefix\x1b[?104"))
	if m.alt {
		t.Fatal("alternate screen set before the full sequence arrived")
	}
	m.feed([]byte("9hrest"))
	if !m.alt {
		t.Fatal("split alternate-screen enter sequence not detected")
	}
	m.feed([]byte("\x1b[?2004h"))
	if !m.bracketed {
		t.Fatal("bracketed paste not detected")
	}
	m.feed([]byte("\x1b[?1;1049l"))
	if m.alt || m.appCursor {
		t.Fatalf("multi-parameter reset failed: %+v", m)
	}
	m.feed([]byte("\x1b[A"))
	if m.alt || !m.bracketed {
		t.Fatal("non-DECSET escape changed modes")
	}
}

func TestNormalizeInput(t *testing.T) {
	enter := []byte("\r\n")
	got := normalizeInput([]byte("\r"), false, enter)
	if string(got) != "\r\n" {
		t.Fatalf("shell Enter = %q, want CRLF", got)
	}
	bashEnter := []byte("\r")
	got = normalizeInput([]byte("\r"), false, bashEnter)
	if string(got) != "\r" {
		t.Fatalf("bash Enter = %q, want CR", got)
	}
	got = normalizeInput([]byte("\r"), true, enter)
	if string(got) != "\r" {
		t.Fatalf("full-screen Enter = %q, want CR", got)
	}
	got = normalizeInput([]byte{0x7f}, false, enter)
	if len(got) != 1 || got[0] != 0x08 {
		t.Fatalf("backspace = %v, want BS", got)
	}
	if got = normalizeInput([]byte{0x7f}, true, enter); len(got) != 1 || got[0] != 0x7f {
		t.Fatalf("full-screen backspace = %v, want DEL", got)
	}
	got = normalizeInput([]byte("abc"), false, enter)
	if string(got) != "abc" {
		t.Fatalf("text = %q", got)
	}
}
