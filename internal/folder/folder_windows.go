//go:build windows

// Package folder opens the platform's directory picker.
package folder

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32         = syscall.NewLazyDLL("shell32.dll")
	ole32           = syscall.NewLazyDLL("ole32.dll")
	procBrowse      = shell32.NewProc("SHBrowseForFolderW")
	procPathFromIDL = shell32.NewProc("SHGetPathFromIDListW")
	procFreeIDL     = ole32.NewProc("CoTaskMemFree")
)

type browseInfo struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

const (
	bifReturnOnlyFSDirs = 0x00000001
	bifEditBox          = 0x00000010
	bifNewDialogStyle   = 0x00000040
)

// Pick shows a folder picker and returns the selected directory. An empty
// result with a nil error means the user cancelled.
func Pick(title string) (string, error) {
	// SHBrowseForFolderW needs a COM apartment on the calling thread. Use a
	// locked goroutine so it never blocks Keel's frame loop.
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
			done <- result{err: fmt.Errorf("initialize folder dialog: %w", err)}
			return
		}
		defer windows.CoUninitialize()

		caption, err := windows.UTF16PtrFromString(title)
		if err != nil {
			done <- result{err: err}
			return
		}
		display := make([]uint16, windows.MAX_PATH)
		bi := browseInfo{
			pszDisplayName: &display[0],
			lpszTitle:      caption,
			ulFlags:        bifReturnOnlyFSDirs | bifEditBox | bifNewDialogStyle,
		}
		pidl, _, _ := procBrowse.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 { // cancelled
			done <- result{}
			return
		}
		defer procFreeIDL.Call(pidl)

		pathBuf := make([]uint16, windows.MAX_PATH)
		ok, _, _ := procPathFromIDL.Call(pidl, uintptr(unsafe.Pointer(&pathBuf[0])))
		if ok == 0 {
			done <- result{err: fmt.Errorf("resolve selected folder")}
			return
		}
		done <- result{path: windows.UTF16ToString(pathBuf)}
	}()
	r := <-done
	return r.path, r.err
}
