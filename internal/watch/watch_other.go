//go:build !windows

// Package watch has no native backend outside Windows; the UI keeps its last
// known state until the user refreshes it explicitly.
package watch

// OnChange receives one batch of changes for dir.
type OnChange func(dir string, names []string)

// Watcher is a no-op on platforms without a directory notification backend.
type Watcher struct{}

func New(OnChange) *Watcher { return &Watcher{} }

func (*Watcher) Add(string)    {}
func (*Watcher) Remove(string) {}
func (*Watcher) Close()        {}
