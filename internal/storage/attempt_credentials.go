package storage

import (
	"crypto/subtle"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// CheckAttemptCredentials is step 2 of ADR-0025 Section 6.6, shared by both repositories: before
// any lock, event or other state read, a commit, renewal or decline must name an attempt of the
// job (attemptFound: attempts.id and attempts.job_id both match), carry that attempt's lease token
// (constant-time digest compare) and come from its worker. Token is checked before worker, as in
// the locked order. An unknown or foreign attempt ID gets ErrStaleAttempt, never
// ErrAttemptNotFound, so the answer does not disclose which attempt IDs exist.
func CheckAttemptCredentials(attemptFound bool, storedWorkerID, storedTokenHash, leaseToken, workerID string) error {
	if !attemptFound {
		return domain.ErrStaleAttempt
	}
	if subtle.ConstantTimeCompare([]byte(storedTokenHash), []byte(domain.HashLeaseToken(leaseToken))) != 1 {
		return domain.ErrStaleAttempt
	}
	if storedWorkerID != workerID {
		return &domain.WorkerMismatchError{AssignedWorker: storedWorkerID, ReportingWorker: workerID}
	}
	return nil
}

// checkAttemptCredentialsLocked is ADR-0025 Section 6.6 steps 1 and 2 for the in-memory
// repository: the job must exist (ErrJobNotFound), then CheckAttemptCredentials. Must be called
// with mu held; it reads only the job's existence and the named attempt.
func (r *InMemoryRepository) checkAttemptCredentialsLocked(jobID, attemptID, leaseToken, workerID string) error {
	if _, ok := r.jobs[jobID]; !ok {
		return domain.ErrJobNotFound
	}
	att, ok := r.attempts[attemptID]
	if !ok || att.JobID != jobID {
		return CheckAttemptCredentials(false, "", "", leaseToken, workerID)
	}
	return CheckAttemptCredentials(true, att.WorkerID, att.LeaseTokenHash, leaseToken, workerID)
}
