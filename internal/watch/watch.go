//go:build windows

// Package watch reports filesystem changes through Win32 directory change
// notifications. It replaces periodic directory scans so an idle Forkdesk
// performs no polling work.
package watch

import (
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OnChange receives one batch of changes for dir. names are file names in
// that directory; nil means the directory itself changed or became unreadable.
type OnChange func(dir string, names []string)

type dirWatch struct {
	dir      string
	handle   windows.Handle
	event    windows.Handle
	ov       *windows.Overlapped
	buf      []byte
	stop     chan struct{}
	stopOnce sync.Once
	ready    chan struct{}
}

func (d *dirWatch) signal() {
	d.stopOnce.Do(func() { close(d.stop) })
	_ = windows.CancelIoEx(d.handle, d.ov)
	_ = windows.SetEvent(d.event)
}

func (d *dirWatch) release() {
	if d.handle != 0 {
		_ = windows.CloseHandle(d.handle)
	}
	if d.event != 0 {
		_ = windows.CloseHandle(d.event)
	}
}

// Watcher owns one ReadDirectoryChangesW request per watched directory.
type Watcher struct {
	mu       sync.Mutex
	dirs     map[string]*dirWatch
	onChange OnChange
}

func New(onChange OnChange) *Watcher {
	return &Watcher{dirs: map[string]*dirWatch{}, onChange: onChange}
}

// Add starts watching dir. It is idempotent and blocks until the first async
// read has been issued, so a change made right after Add is never missed.
func (w *Watcher) Add(dir string) {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	_, exists := w.dirs[dir]
	w.mu.Unlock()
	if exists {
		return
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return
	}
	handle, err := windows.CreateFile(path, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return
	}
	d := &dirWatch{
		dir: dir, handle: handle, event: event,
		ov:   &windows.Overlapped{HEvent: event},
		buf:  make([]byte, 64<<10),
		stop: make(chan struct{}), ready: make(chan struct{}),
	}
	w.mu.Lock()
	if _, exists := w.dirs[dir]; exists {
		w.mu.Unlock()
		d.release()
		return
	}
	w.dirs[dir] = d
	w.mu.Unlock()
	go w.loop(d)
	<-d.ready
}

// Remove stops watching dir. It never waits for the read loop: callbacks may
// call it from the loop's own goroutine, and waiting there would deadlock.
func (w *Watcher) Remove(dir string) {
	dir = filepath.Clean(dir)
	w.mu.Lock()
	d := w.dirs[dir]
	delete(w.dirs, dir)
	w.mu.Unlock()
	if d != nil {
		d.signal()
	}
}

// Close stops all watches. Handles are released by the read loops themselves.
func (w *Watcher) Close() {
	w.mu.Lock()
	dirs := make([]*dirWatch, 0, len(w.dirs))
	for _, d := range w.dirs {
		dirs = append(dirs, d)
	}
	w.dirs = map[string]*dirWatch{}
	w.mu.Unlock()
	for _, d := range dirs {
		d.signal()
	}
}

const changeMask = windows.FILE_NOTIFY_CHANGE_FILE_NAME |
	windows.FILE_NOTIFY_CHANGE_DIR_NAME |
	windows.FILE_NOTIFY_CHANGE_SIZE |
	windows.FILE_NOTIFY_CHANGE_LAST_WRITE |
	windows.FILE_NOTIFY_CHANGE_CREATION

func (w *Watcher) loop(d *dirWatch) {
	defer func() {
		w.mu.Lock()
		if w.dirs[d.dir] == d {
			delete(w.dirs, d.dir)
		}
		w.mu.Unlock()
		d.release()
	}()
	for {
		select {
		case <-d.stop:
			return
		default:
		}
		_ = windows.ResetEvent(d.event)
		var bytes uint32
		err := windows.ReadDirectoryChanges(d.handle, &d.buf[0], uint32(len(d.buf)), false,
			changeMask, &bytes, d.ov, 0)
		if err != nil && err != windows.ERROR_IO_PENDING {
			closeOnce(d.ready)
			w.notify(d, nil)
			return
		}
		closeOnce(d.ready)
		res, waitErr := windows.WaitForSingleObject(d.event, windows.INFINITE)
		select {
		case <-d.stop:
			return
		default:
		}
		if waitErr != nil || res != windows.WAIT_OBJECT_0 {
			return
		}
		var done uint32
		if err := windows.GetOverlappedResult(d.handle, d.ov, &done, false); err != nil {
			if err != windows.ERROR_OPERATION_ABORTED {
				w.notify(d, nil)
			}
			return
		}
		w.notify(d, notifyNames(d.buf[:done]))
	}
}

func closeOnce(ch chan struct{}) {
	select {
	case <-ch:
	default:
		close(ch)
	}
}

func (w *Watcher) notify(d *dirWatch, names []string) {
	if w.onChange != nil {
		w.onChange(d.dir, names)
	}
}

func notifyNames(buf []byte) []string {
	var names []string
	nameOffset := uint32(unsafe.Offsetof(windows.FileNotifyInformation{}.FileName))
	for off := uint32(0); off+nameOffset <= uint32(len(buf)); {
		rec := (*windows.FileNotifyInformation)(unsafe.Pointer(&buf[off]))
		n := rec.FileNameLength / 2
		if n > 0 && uint64(off)+uint64(nameOffset)+uint64(rec.FileNameLength) <= uint64(len(buf)) {
			names = append(names, windows.UTF16ToString(unsafe.Slice(&rec.FileName, n)))
		}
		if rec.NextEntryOffset == 0 || uint64(off)+uint64(rec.NextEntryOffset) >= uint64(len(buf)) {
			break
		}
		off += rec.NextEntryOffset
	}
	return names
}
