// Package config reads Forkdesk's JSON settings from the per-user config
// directory (Windows %APPDATA%, macOS Application Support, XDG on Linux).
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"forkdesk/internal/cmdline"
	"forkdesk/internal/state"
)

const configVersion = 1

// Server is one configured ACP agent server.
type Server struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
}

// Config is the user-editable configuration file.
type Config struct {
	Version     int      `json:"version"`
	TextScale   float32  `json:"text_scale"`
	Shell       string   `json:"shell"`
	BorderColor string   `json:"border_color"`
	ACPServers  []Server `json:"acp_servers"`
}

// mergeDefaultServers adds shipped servers that are missing from an older
// config instead of replacing the user's own entries.
func mergeDefaultServers(servers []Server) ([]Server, bool) {
	defaults := Default().ACPServers
	seen := make(map[string]int, len(servers))
	for i, s := range servers {
		seen[s.Command] = i
	}
	changed := false
	for _, d := range defaults {
		i, ok := seen[d.Command]
		if !ok {
			servers = append(servers, d)
			changed = true
			continue
		}
		if servers[i].Name == "" {
			servers[i].Name = d.Name
			changed = true
		}
	}
	return servers, changed
}

// ParseColor reads #RRGGBB or #RRGGBBAA.
func ParseColor(s string) (color.NRGBA, error) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 && len(s) != 8 {
		return color.NRGBA{}, fmt.Errorf("invalid color %q", s)
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.NRGBA{}, err
	}
	c := color.NRGBA{A: 0xff}
	if len(s) == 8 {
		c.R, c.G, c.B, c.A = uint8(n>>24), uint8(n>>16), uint8(n>>8), uint8(n)
	} else {
		c.R, c.G, c.B = uint8(n>>16), uint8(n>>8), uint8(n)
	}
	return c, nil
}

// DefaultAgentCommand is the shipped ACP agent command. All platforms use the
// same name; Windows resolves .exe through PATHEXT.
func DefaultAgentCommand() string { return "opencode" }

// SupportedShells lists the shell presets the terminal supports on Windows.
// The value is a command line; users may also supply any custom command.
var SupportedShells = []struct {
	Name    string
	Command string
}{
	{"CMD", "cmd.exe"},
	{"PowerShell", "powershell.exe -NoLogo"},
	{"PowerShell 7", "pwsh.exe -NoLogo"},
	{"Git Bash", "bash.exe -i"},
}

// DefaultShell is the system shell for the current platform. On Unix we honor
// $SHELL and fall back to /bin/sh.
func DefaultShell() string {
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	if shell := os.Getenv("SHELL"); shell != "" {
		return shell
	}
	return "/bin/sh"
}

// normalizeShell only fills in the default when no shell is configured. An
// explicit choice (CMD / PowerShell / pwsh / bash or a custom command) is
// always kept.
func normalizeShell(s string) (string, bool) {
	if s == "" {
		return DefaultShell(), true
	}
	return s, false
}

// normalizeServerCommand drops the .exe suffix from the shipped agent command.
// Custom commands (including explicit paths) are left untouched.
func normalizeServerCommand(command string) string {
	if strings.EqualFold(command, "opencode.exe") {
		return strings.TrimSuffix(command, ".exe")
	}
	return command
}

// Default returns the shipped settings.
func Default() Config {
	return Config{
		Version:     configVersion,
		TextScale:   1,
		Shell:       DefaultShell(),
		BorderColor: "#6b7280",
		ACPServers: []Server{
			{Name: "OpenCode", Command: DefaultAgentCommand(), Args: []string{"acp"}},
		},
	}
}

// Dir is the configuration directory: %APPDATA%\Forkdesk.
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "Forkdesk")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// Path is the config.json path.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load reads config.json, creating it with defaults on first run.
func Load() (Config, error) {
	path, err := Path()
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		cfg := Default()
		if err := Save(cfg); err != nil {
			return Config{}, err
		}
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	migrate := false
	if cfg.Version == 0 {
		cfg.Version = configVersion
	}
	if cfg.TextScale <= 0 {
		cfg.TextScale = 1
	}
	// The old default produced garbled CJK output on Windows consoles. Bash
	// needs -i to show a prompt when std handles are pipes.
	if shell, changed := normalizeShell(cfg.Shell); changed {
		cfg.Shell = shell
		migrate = true
	}
	for i := range cfg.ACPServers {
		normalized := normalizeServerCommand(cfg.ACPServers[i].Command)
		if normalized != cfg.ACPServers[i].Command {
			cfg.ACPServers[i].Command = normalized
			migrate = true
		}
	}
	if cfg.BorderColor == "" {
		cfg.BorderColor = Default().BorderColor
		migrate = true
	}
	merged, changed := mergeDefaultServers(cfg.ACPServers)
	if changed {
		cfg.ACPServers = merged
		migrate = true
	}
	if migrate {
		if err := Save(cfg); err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

// Save writes config.json atomically.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	cfg.Version = configVersion
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".config-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// CommandLine renders a server as a single command string for ACP clients.
func CommandLine(s Server) string {
	line := cmdline.Quote(s.Command)
	for _, arg := range s.Args {
		line += " " + cmdline.Quote(arg)
	}
	return line
}

// ToAgents converts configured servers into persisted agent records.
func ToAgents(servers []Server) []state.AgentConfig {
	out := make([]state.AgentConfig, 0, len(servers))
	for _, s := range servers {
		name := s.Name
		if name == "" {
			name = filepath.Base(s.Command)
		}
		out = append(out, state.AgentConfig{
			ID: s.Command, Name: name, Command: CommandLine(s), Args: s.Args,
		})
	}
	return out
}
