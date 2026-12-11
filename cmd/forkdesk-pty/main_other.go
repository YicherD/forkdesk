//go:build !windows

package main

// The helper is only used on Windows; native PTYs work directly elsewhere.
func main() {}
