package config

import (
	"runtime"
	"testing"
)

func TestMergeDefaultServers(t *testing.T) {
	got, changed := mergeDefaultServers(nil)
	if !changed || len(got) != 1 {
		t.Fatalf("merged=%+v changed=%v", got, changed)
	}
	if got[0].Command != DefaultAgentCommand() || got[0].Name != "OpenCode" {
		t.Fatalf("default server = %+v", got)
	}
	// An existing server with the same command is not duplicated.
	got, changed = mergeDefaultServers([]Server{{Name: "OpenCode", Command: DefaultAgentCommand(), Args: []string{"acp"}}})
	if changed || len(got) != 1 {
		t.Fatalf("duplicate merge: %+v changed=%v", got, changed)
	}
}

func TestPlatformDefaults(t *testing.T) {
	cfg := Default()
	if cfg.TextScale != 1 || len(cfg.ACPServers) != 1 {
		t.Fatalf("defaults: %+v", cfg)
	}
	if cfg.Shell != DefaultShell() {
		t.Fatalf("shell = %q, want %q", cfg.Shell, DefaultShell())
	}
	if cfg.ACPServers[0].Name != "OpenCode" || cfg.ACPServers[0].Command != "opencode" {
		t.Fatalf("agent = %+v", cfg.ACPServers[0])
	}
	if DefaultAgentCommand() != "opencode" {
		t.Fatalf("agent command = %q", DefaultAgentCommand())
	}
	if runtime.GOOS == "windows" && cfg.Shell != "cmd.exe" {
		t.Fatalf("windows shell = %q, want cmd.exe", cfg.Shell)
	}
	if runtime.GOOS != "windows" && cfg.Shell == "" {
		t.Fatal("unix shell is empty")
	}
}

func TestParseColor(t *testing.T) {
	c, err := ParseColor("#6b7280")
	if err != nil || c.R != 0x6b || c.G != 0x72 || c.B != 0x80 || c.A != 0xff {
		t.Fatalf("color=%+v err=%v", c, err)
	}
	c, err = ParseColor("#11223344")
	if err != nil || c.A != 0x44 {
		t.Fatalf("rgba=%+v err=%v", c, err)
	}
}

func TestDefaultAndCommandLine(t *testing.T) {
	cfg := Default()
	cmd := cfg.ACPServers[0].Command + " acp"
	if got := CommandLine(cfg.ACPServers[0]); got != cmd {
		t.Fatalf("command line = %q, want %q", got, cmd)
	}
	agents := ToAgents(cfg.ACPServers)
	if len(agents) != 1 || agents[0].Name != "OpenCode" || agents[0].Command != cmd {
		t.Fatalf("agents: %+v", agents)
	}
}

func TestNormalizeShellAndServerCommand(t *testing.T) {
	if got, changed := normalizeShell(""); !changed || got != DefaultShell() {
		t.Fatalf("empty shell: %q %v", got, changed)
	}
	if got, changed := normalizeShell("bash.exe -i"); changed || got != "bash.exe -i" {
		t.Fatalf("bash shell should be kept: %q %v", got, changed)
	}
	if got, changed := normalizeShell("pwsh.exe -NoLogo"); changed || got != "pwsh.exe -NoLogo" {
		t.Fatalf("pwsh shell should be kept: %q %v", got, changed)
	}
	if got := normalizeServerCommand("opencode.exe"); got != "opencode" {
		t.Fatalf("legacy agent: %q", got)
	}
	if got := normalizeServerCommand(`C:\tools\editor.exe`); got != `C:\tools\editor.exe` {
		t.Fatalf("custom path changed: %q", got)
	}
	if got, changed := normalizeShell("fish -i"); changed || got != "fish -i" {
		t.Fatalf("custom shell: %q %v", got, changed)
	}
}
