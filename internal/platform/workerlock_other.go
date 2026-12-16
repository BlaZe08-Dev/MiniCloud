//go:build !linux

package platform

import (
	"fmt"
	"runtime"
)

func acquireWorkerLock(stateDir, workerID string) (*WorkerLock, error) {
	return nil, fmt.Errorf("worker-id lock is not supported on %s", runtime.GOOS)
}

// Close is a no-op on platforms without worker-id lock support.
func (l *WorkerLock) Close() error {
	return nil
}
