package desktop

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// logSyncDelay is how long a written line may wait before the log is synced.
const logSyncDelay = 200 * time.Millisecond

// logFile is armarium.log, rotated to armarium.1.log … armarium.<keep>.log
// when it would grow past max bytes.
//
// Every write goes straight to the file, and the file is flushed shortly
// after. On Windows the size a directory listing (Explorer, `dir`,
// Get-ChildItem) shows for a file another handle keeps open is only brought up
// to date when that handle flushes or closes, so the log looked empty (0
// bytes) from the first start until something reopened it (REPLY-31 §4). A
// flush syncs the file and moves the writes to a fresh handle, closing the
// one that wrote; one flush per burst of lines keeps a scan's warnings cheap.
type logFile struct {
	mu      sync.Mutex
	dir     string
	max     int64
	keep    int
	f       *os.File
	size    int64
	syncing *time.Timer          // a flush is due
	sync    func(*os.File) error // (*os.File).Sync; a test hook
	closed  bool
}

// NewLogFile opens the log in dir (5 MiB and 3 old files suit the app).
func NewLogFile(dir string, maxBytes int64, keep int) (io.WriteCloser, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := &logFile{dir: dir, max: maxBytes, keep: keep, sync: (*os.File).Sync}
	return l, l.open()
}

func (l *logFile) name(i int) string {
	if i == 0 {
		return filepath.Join(l.dir, "armarium.log")
	}
	return filepath.Join(l.dir, fmt.Sprintf("armarium.%d.log", i))
}

func (l *logFile) open() error {
	f, err := os.OpenFile(l.name(0), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, fi.Size()
	return nil
}

func (l *logFile) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > 0 && l.size+int64(len(p)) > l.max {
		l.f.Close()
		os.Remove(l.name(l.keep))
		for i := l.keep - 1; i >= 0; i-- {
			os.Rename(l.name(i), l.name(i+1))
		}
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	if !l.closed && l.syncing == nil {
		l.syncing = time.AfterFunc(logSyncDelay, l.flush)
	}
	return n, err
}

func (l *logFile) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.syncing = nil
	if l.closed {
		return
	}
	l.sync(l.f)
	// Open the new handle first: if that fails, keep writing to the old one.
	if f, err := os.OpenFile(l.name(0), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		l.f.Close()
		l.f = f
	}
}

func (l *logFile) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.syncing != nil {
		l.syncing.Stop()
		l.syncing = nil
	}
	l.closed = true
	l.sync(l.f)
	return l.f.Close()
}
