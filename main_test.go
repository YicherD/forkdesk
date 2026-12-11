package main

import "testing"

func TestShellFromConfig(t *testing.T) {
	if got := shellFromConfig("fish -i", "cmd.exe"); got != "fish -i" {
		t.Fatalf("flag override = %q", got)
	}
	if got := shellFromConfig("", "cmd.exe"); got != "cmd.exe" {
		t.Fatalf("configured shell = %q", got)
	}
	if got := shellFromConfig("", ""); got != "" {
		t.Fatalf("empty fallback = %q", got)
	}
}
