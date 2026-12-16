package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const maxWorkerIDLength = 128

// ErrWorkerLockUnsupported is returned by AcquireWorkerLock on platforms that do not
// implement the worker-ID lock (ADR-0026 Section 6.3, OD-08).
var ErrWorkerLockUnsupported = errors.New("worker-id lock is not supported on this platform")

// ValidWorkerID reports whether id matches the coordinator's identifier rule
// ([A-Za-z0-9_-], 1 to 128 bytes), so it is safe to embed in a lock file name.
func ValidWorkerID(id string) bool {
	if len(id) == 0 || len(id) > maxWorkerIDLength {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-' {
			continue
		}
		return false
	}
	return true
}

// WorkerLock holds an exclusive advisory lock on <stateDir>/worker-<workerID>.lock
// for the lifetime of a worker process (ADR-0026 Section 6.3).
type WorkerLock struct {
	f    *os.File
	path string
}

// Path returns the lock file path, or "" if l is nil.
func (l *WorkerLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

// AcquireWorkerLock acquires an exclusive, non-blocking flock on
// <stateDir>/worker-<workerID>.lock (mode 0600). The caller must keep the returned
// WorkerLock open for the life of the process and call Close on shutdown.
func AcquireWorkerLock(stateDir, workerID string) (*WorkerLock, error) {
	if !ValidWorkerID(workerID) {
		return nil, fmt.Errorf("invalid worker id %q: must be 1 to %d bytes of [A-Za-z0-9_-]", workerID, maxWorkerIDLength)
	}
	if stateDir == "" {
		return nil, errors.New("node state directory is empty")
	}
	return acquireWorkerLock(filepath.Clean(stateDir), workerID)
}
