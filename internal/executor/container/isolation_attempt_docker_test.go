//go:build docker

package container

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// TestDocker_AttemptIsolation_KilledAttemptFilesInvisible verifies that when attempt 1 of a job
// writes marker files into /work, /tmp, and /dev/shm and is killed with docker kill, attempt 2 of
// the same job cannot see any of those files (ADR-0024 Section 3.2; RISK-REGISTER-1 Section 2b).
func TestDocker_AttemptIsolation_KilledAttemptFilesInvisible(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)

	const jobID = "job_iso_rr1"
	a1ID := nm("iso-a1")
	a2ID := nm("iso-a2")
	a1Name := "mc-" + a1ID
	marker := "attempt1-" + testRun

	makePayload := func(script string) []byte {
		t.Helper()
		raw, err := json.Marshal(map[string]any{
			"image":   dockerTestImage,
			"command": []string{"sh", "-c", script},
		})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}

	ctx1, cancel1 := context.WithTimeout(
		executor.WithAttempt(
			executor.WithMemoryMB(context.Background(), 64),
			executor.AttemptInfo{JobID: jobID, AttemptID: a1ID, TimeoutSeconds: 60},
		),
		time.Minute,
	)
	defer cancel1()

	a1Script := "set -eu\n" +
		"echo " + marker + " > /work/a1.marker\n" +
		"echo " + marker + " > /tmp/a1.marker\n" +
		"echo " + marker + " > /dev/shm/a1.marker\n" +
		"touch /work/.ready\n" +
		"exec sleep 300\n"

	done1 := make(chan error, 1)
	go func() {
		_, err := task.Execute(ctx1, makePayload(a1Script))
		done1 <- err
	}()

	// Wait until attempt 1's container is running and has written all three markers.
	waitCtx, waitCancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer waitCancel()
	var seen string
	for {
		out, err := task.dockerOut(waitCtx, "exec", a1Name, "sh", "-c",
			"test -f /work/.ready && cat /work/a1.marker /tmp/a1.marker /dev/shm/a1.marker")
		if err == nil && strings.Count(string(out), marker) == 3 {
			seen = string(out)
			break
		}
		if waitCtx.Err() != nil {
			cancel1()
			<-done1
			t.Fatalf("attempt 1 markers not observed within 30s (last out=%q, err=%v)", out, err)
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Logf("attempt 1 (%s, job %s) confirmed 3 markers present:\n%s", a1Name, jobID, seen)

	// Kill attempt 1 forcibly (SIGKILL via docker kill).
	killCtx, killCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer killCancel()
	if out, err := task.dockerOut(killCtx, "kill", a1Name); err != nil {
		cancel1()
		<-done1
		t.Fatalf("docker kill %s failed: %v %s", a1Name, err, out)
	}

	err1 := <-done1
	t.Logf("attempt 1 exited after docker kill with err: %v", err1)
	if err1 == nil {
		t.Fatal("attempt 1 succeeded after docker kill, want error")
	}
	if exists(task, a1Name) {
		t.Fatalf("attempt 1 container %s still exists after Execute returned", a1Name)
	}

	// Attempt 2 runs the SAME job ID and checks /work, /tmp, and /dev/shm are completely clean.
	ctx2, cancel2 := context.WithTimeout(
		executor.WithAttempt(
			executor.WithMemoryMB(context.Background(), 64),
			executor.AttemptInfo{JobID: jobID, AttemptID: a2ID, TimeoutSeconds: 60},
		),
		time.Minute,
	)
	defer cancel2()

	a2Script := `
set -u
test ! -e /work/a1.marker && echo work_marker=absent || echo work_marker=PRESENT
test ! -e /tmp/a1.marker && echo tmp_marker=absent || echo tmp_marker=PRESENT
test ! -e /dev/shm/a1.marker && echo shm_marker=absent || echo shm_marker=PRESENT
echo work_ls=$(ls -A /work | wc -l)
echo tmp_ls=$(ls -A /tmp | wc -l)
echo shm_ls=$(ls -A /dev/shm | wc -l)
`
	out2, err2 := task.Execute(ctx2, makePayload(a2Script))
	t.Logf("attempt 2 (%s, job %s) output:\n%s", "mc-"+a2ID, jobID, out2)
	if err2 != nil {
		t.Fatalf("attempt 2 failed: %v", err2)
	}
	for _, want := range []string{
		"work_marker=absent",
		"tmp_marker=absent",
		"shm_marker=absent",
		"work_ls=0",
		"tmp_ls=0",
		"shm_ls=0",
	} {
		if !strings.Contains(out2, want) {
			t.Errorf("attempt 2 output missing %q:\n%s", want, out2)
		}
	}
}
