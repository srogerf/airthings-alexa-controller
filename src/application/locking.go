// locking.go enforces one active controller per canonical configuration path.

package application

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// ErrControllerActive means another active operation owns the configuration.
var ErrControllerActive = errors.New("another controller operation is already active for this configuration")

func configurationLockPath(path string) (string, error) {
	canonical, err := filepath.Abs(path)
	if err == nil {
		canonical, err = filepath.EvalSymlinks(canonical)
	}
	if err != nil {
		return "", errors.New("cannot resolve configuration path for instance locking")
	}
	digest := sha256.Sum256([]byte(canonical))
	return filepath.Join(filepath.Dir(canonical), ".controller-locks", fmt.Sprintf("%x.lock", digest[:])), nil
}

func (a *Application) withActiveLock(operation func() error) error {
	if !a.activeMu.TryLock() {
		return ErrControllerActive
	}
	defer a.activeMu.Unlock()
	// New supports injected, in-memory runtimes with no configuration file.
	// Load adds the shared filesystem identity used by every executable startup mode.
	if a.lockPath == "" {
		return operation()
	}
	directory := filepath.Dir(a.lockPath)
	if err := os.Mkdir(directory, 0700); err != nil && !os.IsExist(err) {
		return errors.New("cannot create private configuration lock directory; check installation and permissions")
	}
	if err := checkPrivateDirectory(directory); err != nil {
		return err
	}
	lock, err := lockPrivateFile(a.lockPath)
	if err != nil {
		return err
	}
	defer lock.Close()
	return operation()
}

func checkPrivateDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("controller locking requires an existing private directory (mode 0700)")
	}
	if owner, ok := info.Sys().(*syscall.Stat_t); !ok || int64(owner.Uid) != int64(os.Geteuid()) {
		return errors.New("controller lock directory must be owned by this account")
	}
	return nil
}

func lockPrivateFile(path string) (*os.File, error) {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600) // #nosec G304 -- Local lock in a validated private directory; symlinks and nonregular files are rejected.
	if err != nil {
		return nil, errors.New("cannot open controller lock file")
	}
	info, err := lock.Stat()
	if err == nil {
		owner, ok := info.Sys().(*syscall.Stat_t)
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || !ok || int64(owner.Uid) != int64(os.Geteuid()) {
			err = errors.New("controller lock must be a private regular file owned by this account")
		}
	}
	if err == nil {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if err != nil {
		closeErr := lock.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.Join(ErrControllerActive, closeErr)
		}
		return nil, errors.New("controller lock is unsafe or could not be acquired")
	}
	return lock, nil
}
