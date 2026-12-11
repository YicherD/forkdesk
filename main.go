// Forkdesk is a lightweight workspace-based ACP client built with Keel.
package main

import (
	"flag"
	"fmt"
	"log"
	"runtime/debug"

	"forkdesk/internal/config"
	"forkdesk/internal/ui"
	"forkdesk/internal/version"
)

// shellFromConfig lets -shell override config.json, otherwise the configured
// shell is used. An empty fallback keeps ui.Run's own default logic intact.
func shellFromConfig(flagValue, configured string) string {
	if flagValue != "" {
		return flagValue
	}
	return configured
}

func main() {
	showVersion := flag.Bool("version", false, "print version and exit")
	workspace := flag.String("workspace", "", "workspace root directory (default: welcome page)")
	agent := flag.String("agent", "", "ACP agent server command (default: "+ui.DefaultAgent+")")
	shell := flag.String("shell", "", "shell started in the terminal panel (default: "+config.DefaultShell()+")")
	smoke := flag.Bool("smoke", false, "close the main window after three seconds")
	dark := flag.Bool("dark", false, "use the dark theme")
	flag.Parse()

	// Bound the live heap: long-running GUI sessions must not grow until the
	// machine swaps. A soft limit makes the GC reclaim frame-scoped allocations
	// earlier without changing rendering or responsiveness.
	debug.SetMemoryLimit(768 << 20)

	if *showVersion {
		fmt.Println(version.Version)
		return
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	shellCommand := shellFromConfig(*shell, cfg.Shell)
	if err := ui.Run(ui.Config{
		Version:     version.Version,
		Workspace:   *workspace,
		Agent:       *agent,
		Shell:       shellCommand,
		TextScale:   cfg.TextScale,
		BorderColor: cfg.BorderColor,
		Servers:     cfg.ACPServers,
		Dark:        *dark,
		Smoke:       *smoke,
	}); err != nil {
		log.Fatal(err)
	}
}
