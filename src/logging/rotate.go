// rotate.go writes private logs with bounded size and numbered backup retention.

package logging

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

type RotatingFile struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	backups  int
	file     *os.File
	size     int64
}

// Open creates a private rotating writer without changing existing permissions.
func Open(path string, maxBytes int64, backups int) (*RotatingFile, error) {
	if maxBytes < 1 || backups < 1 || backups > 20 {
		return nil, errors.New("log size must be positive and retained backups must be between 1 and 20")
	}
	directory, err := os.Lstat(filepath.Dir(path))
	if err != nil || !directory.IsDir() || directory.Mode().Perm()&0077 != 0 {
		return nil, errors.New("log directory must exist and be private (mode 0700)")
	}
	if owner, ok := directory.Sys().(*syscall.Stat_t); !ok || int64(owner.Uid) != int64(os.Geteuid()) {
		return nil, errors.New("log directory must be owned by this account")
	}
	writer := &RotatingFile{path: path, maxBytes: maxBytes, backups: backups}
	for i := 0; i <= backups; i++ {
		name := path
		if i > 0 {
			name = writer.backupPath(i)
		}
		info, err := os.Lstat(name)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !privateRegular(info) {
			return nil, errors.New("log files and backups must be private regular files owned by this account")
		}
	}
	if err := writer.open(); err != nil {
		return nil, err
	}
	return writer, nil
}

func privateRegular(info os.FileInfo) bool {
	owner, ok := info.Sys().(*syscall.Stat_t)
	return info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0 && ok && int64(owner.Uid) == int64(os.Geteuid())
}

func (w *RotatingFile) open() error {
	file, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600) // #nosec G304 -- Operator-selected private log path; symlinks, ownership and regular-file mode are checked.
	if err != nil {
		return errors.New("cannot open private log file")
	}
	info, err := file.Stat()
	if err != nil || !privateRegular(info) {
		if closeErr := file.Close(); closeErr != nil {
			return errors.New("cannot close rejected log file")
		}
		return errors.New("log must be a private regular file owned by this account")
	}
	w.file, w.size = file, info.Size()
	return nil
}

func (w *RotatingFile) backupPath(index int) string { return fmt.Sprintf("%s.%d", w.path, index) }

func (w *RotatingFile) rotate() error {
	if err := w.file.Close(); err != nil {
		return errors.New("cannot close log for rotation")
	}
	w.file = nil
	for i := w.backups; i >= 1; i-- {
		source := w.path
		if i > 1 {
			source = w.backupPath(i - 1)
		}
		if err := os.Rename(source, w.backupPath(i)); err != nil && !os.IsNotExist(err) {
			return errors.New("cannot rotate private log backups")
		}
	}
	return w.open()
}

func (w *RotatingFile) Write(data []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return 0, io.ErrClosedPipe
	}
	if len(data) == 0 {
		return 0, nil
	}
	if w.size > 0 && (w.size >= w.maxBytes || int64(len(data)) > w.maxBytes-w.size) {
		if err := w.rotate(); err != nil {
			return 0, err
		}
	}
	count, err := w.file.Write(data)
	w.size += int64(count)
	return count, err
}

func (w *RotatingFile) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file = nil
	return err
}
