//go:build !windows

package term

import "fmt"

// Session is a no-op stub on non-Windows builds.
type Session struct{}

// Start is unavailable outside Windows.
func Start(shell, cwd string, cols, rows int) (*Session, error) {
	return nil, fmt.Errorf("terminal requires Windows ConPTY")
}

func (s *Session) Read(p []byte) (int, error)  { return 0, fmt.Errorf("terminal unavailable") }
func (s *Session) Write(p []byte) (int, error) { return 0, fmt.Errorf("terminal unavailable") }
func (s *Session) Resize(cols, rows int) error { return fmt.Errorf("terminal unavailable") }
func (s *Session) Exited() bool                { return true }
func (s *Session) ExitCode() (uint32, error)   { return 0, nil }
func (s *Session) Close()                      {}
