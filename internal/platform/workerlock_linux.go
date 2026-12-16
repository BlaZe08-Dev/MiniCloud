//go:build linux

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

func acquireWorkerLock(stateDir, workerID string) (*WorkerLock, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, fmt.Errorf("worker id %q state directory %s: %w", workerID, stateDir, err)
	}
	dirInfo, err := os.Lstat(stateDir)
	if err != nil {
		return nil, fmt.Errorf("worker id %q state directory %s: %w", workerID, stateDir, err)
	}
	if dirInfo.Mode()&fs.ModeSymlink != 0 || !dirInfo.IsDir() {
		return nil, fmt.Errorf("worker id %q state directory %s is not a directory", workerID, stateDir)
	}
	lockPath := filepath.Join(stateDir, "worker-"+workerID+".lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("worker id %q lock %s: %w", workerID, lockPath, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("worker id %q lock %s: cannot inspect: %w", workerID, lockPath, err)
	}
	if !info.Mode().IsRegular() {
		_ = f.Close()
		return nil, fmt.Errorf("worker id %q lock %s is not a regular file", workerID, lockPath)
	}

	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("worker id %q is already locked (%s): another worker process with this ID is running", workerID, lockPath)
		}
		return nil, fmt.Errorf("worker id %q lock %s: %w", workerID, lockPath, err)
	}
	return &WorkerLock{f: f, path: lockPath}, nil
}

// Close releases the advisory lock and closes the underlying file descriptor.
func (l *WorkerLock) Close() error {
	if l == nil || l.f == nil {
		return nil
	}
	f := l.f
	l.f = nil
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return f.Close()
}
