// Package logfile writes a log file that is rotated by size, for hosts without journald or logrotate.
package logfile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// retryBytes is how much more is written before a failed rotation is tried again.
const retryBytes = 1 << 20

// File is an io.Writer that appends to Path and keeps up to Keep older files as Path.1 (newest) to Path.N.
type File struct {
	path     string
	maxBytes int64
	keep     int

	mu       sync.Mutex
	f        *os.File
	size     int64
	rotateAt int64
	closed   bool
}

// Open appends to path, creating its directory. A write that would grow the file past maxBytes rotates it first.
func Open(path string, maxBytes int64, keep int) (*File, error) {
	if maxBytes <= 0 || keep < 1 {
		return nil, fmt.Errorf("logfile: invalid limits (%d bytes, %d files)", maxBytes, keep)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return nil, err
	}
	l := &File{path: path, maxBytes: maxBytes, keep: keep, rotateAt: maxBytes}
	if err := l.open(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *File) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, st.Size()
	return nil
}

func (l *File) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, os.ErrClosed
	}
	if l.f != nil && l.size > 0 && l.size+int64(len(p)) > l.rotateAt {
		l.rotate()
	}
	if l.f == nil { // reopening failed after an earlier rotation
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	return n, err
}

// rotate leaves l.f nil when the file cannot be reopened. Windows refuses to rename a file that another
// program holds open without delete sharing. Logging then continues in the same file and rotation is retried later.
func (l *File) rotate() {
	l.f.Close()
	l.f = nil
	moved := l.path + ".rotating"
	if err := os.Rename(l.path, moved); err == nil {
		l.shift(moved)
		l.rotateAt = l.maxBytes
	} else {
		l.rotateAt = l.size + retryBytes
	}
	_ = l.open()
}

func (l *File) shift(moved string) {
	for i := l.keep - 1; i >= 1; i-- {
		if err := os.Rename(l.old(i), l.old(i+1)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			// The older file is in use, so it gets overwritten below instead of shifted.
			continue
		}
	}
	if os.Rename(moved, l.old(1)) != nil {
		os.Remove(moved)
	}
}

func (l *File) old(i int) string { return fmt.Sprintf("%s.%d", l.path, i) }

// Close closes the file. Later writes fail.
func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}
