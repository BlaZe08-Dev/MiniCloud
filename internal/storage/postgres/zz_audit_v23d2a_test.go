package postgres_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/storagetest"
)

func pgDoReq(t *testing.T, method, url, body string) (int, string) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(b)
}

func pgErrCode(t *testing.T, body string) string {
	t.Helper()
	var env struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &env); err != nil {
		t.Fatalf("decode error %q: %v", body, err)
	}
	return env.Error.Code
}

// Attack 4 (PostgreSQL): HTTP-level decline authorization matrix including superseded attempt,
// swept LOST attempt, expired-not-swept (AM-8), and 100x concurrent replay.
func TestPostgres_AuditV23d2a_Attack4_DeclineAuthMatrix(t *testing.T) {
	h, pool, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, 10*time.Second, time.Hour)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
	defer ts.Close()

	n1 := storagetest.NodeTestID(1)
	n2 := storagetest.NodeTestID(2)
	for i, nid := range []string{n1, n2} {
		if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
			NodeID: nid, DisplayName: nid, ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0",
			Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(8192 * domain.MiB)},
		}, storagetest.NodeTestPolicy, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := repo.RecordNodeTelemetry(ctx, nid, domain.NodeTelemetryReport{
			ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(98 + i), Seq: 1,
			NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(6144 * domain.MiB)},
		}, 10*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w1", Version: "1", TotalSlots: 2, SupportedTasks: []string{"echo"}, NodeID: &n1, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w2", Version: "1", TotalSlots: 2, SupportedTasks: []string{"echo"}, NodeID: &n2, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}

	submitAndPoll := func(wid string) (jobID, attID, tok string) {
		st, sb := pgDoReq(t, http.MethodPost, ts.URL+"/v1/jobs",
			`{"task_type":"echo","payload":{"message":"x"},"max_attempts":5,"requirements":{"memory_mb":512}}`)
		if st != 201 {
			t.Fatalf("submit: %d %s", st, sb)
		}
		var j struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(sb), &j)
		st, pb := pgDoReq(t, http.MethodPost, ts.URL+"/v1/workers/"+wid+"/poll", "")
		if st != 200 {
			t.Fatalf("poll: %d %s", st, pb)
		}
		var p struct {
			Assignment struct {
				AttemptID  string `json:"attempt_id"`
				LeaseToken string `json:"lease_token"`
			} `json:"assignment"`
		}
		_ = json.Unmarshal([]byte(pb), &p)
		return j.ID, p.Assignment.AttemptID, p.Assignment.LeaseToken
	}

	// 1. Expired lease BEFORE sweep (AM-8): decline is accepted; /result is also accepted.
	jExp, aExp, tokExp := submitAndPoll("w1")
	if _, err := pool.Exec(ctx, `UPDATE attempts SET lease_expires_at = clock_timestamp() - interval '10 seconds' WHERE id = $1`, aExp); err != nil {
		t.Fatal(err)
	}
	st, bExp := pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, jExp, aExp),
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, tokExp))
	if st != 200 || !strings.Contains(bExp, `"state":"QUEUED"`) {
		t.Fatalf("AM-8 expired-not-swept decline: %d %s", st, bExp)
	}
	_, _ = svc.CancelJob(ctx, jExp)

	// 2. Attempt swept to LOST: decline returns 409 LEASE_EXPIRED and writes nothing.
	jLost, aLost, tokLost := submitAndPoll("w2")
	if _, err := pool.Exec(ctx, `UPDATE attempts SET lease_expires_at = clock_timestamp() - interval '10 seconds' WHERE id = $1`, aLost); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SweepExpiredLeases(ctx, domain.SweepParams{Limit: 100, Backoff: func(int) time.Duration { return 0 }}); err != nil {
		t.Fatal(err)
	}
	evsBeforeLost, _ := repo.ListEventsByJob(ctx, jLost)
	st, bLost := pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, jLost, aLost),
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","reason":"memory"}`, tokLost))
	if st != 409 || pgErrCode(t, bLost) != "LEASE_EXPIRED" {
		t.Fatalf("swept LOST decline: %d %s", st, bLost)
	}
	evsAfterLost, _ := repo.ListEventsByJob(ctx, jLost)
	if len(evsAfterLost) != len(evsBeforeLost) {
		t.Fatalf("swept LOST decline wrote events")
	}
	_, _ = svc.CancelJob(ctx, jLost)

	// 3. Superseded attempt (attempt 1 declined, attempt 2 claimed on w2; attempt 1's token on attempt 2 and on attempt 1).
	h.Advance(t, 20*time.Second) // clear w1 cool-down
	_ = svc.Heartbeat(ctx, "w1", 2)
	_ = svc.Heartbeat(ctx, "w2", 2)
	jSup, a1, tok1 := submitAndPoll("w1")
	st, _ = pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, jSup, a1),
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, tok1))
	if st != 200 {
		t.Fatalf("decline a1: %d", st)
	}
	st, pb2 := pgDoReq(t, http.MethodPost, ts.URL+"/v1/workers/w2/poll", "")
	if st != 200 {
		t.Fatalf("poll a2: %d %s", st, pb2)
	}
	var p2 struct {
		Assignment struct {
			AttemptID  string `json:"attempt_id"`
			LeaseToken string `json:"lease_token"`
		} `json:"assignment"`
	}
	_ = json.Unmarshal([]byte(pb2), &p2)
	// Token of a1 on a2 -> 409 STALE_ATTEMPT_REJECTED (same as /result).
	stD, bD := pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, jSup, p2.Assignment.AttemptID),
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","reason":"memory"}`, tok1))
	stR, bR := pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/result", ts.URL, jSup, p2.Assignment.AttemptID),
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","exit_code":0,"output":"x"}`, tok1))
	if stD != 409 || stR != 409 || pgErrCode(t, bD) != "STALE_ATTEMPT_REJECTED" || pgErrCode(t, bR) != "STALE_ATTEMPT_REJECTED" {
		t.Fatalf("tok1 on a2: decline=%d/%s result=%d/%s", stD, bD, stR, bR)
	}
	// Superseded a1 -> 409 STALE_ATTEMPT_REJECTED (same as /result).
	stD, bD = pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, jSup, a1),
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"memory"}`, tok1))
	stR, bR = pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/result", ts.URL, jSup, a1),
		fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","exit_code":0,"output":"x"}`, tok1))
	if stD != 409 || stR != 409 || pgErrCode(t, bD) != "STALE_ATTEMPT_REJECTED" || pgErrCode(t, bR) != "STALE_ATTEMPT_REJECTED" {
		t.Fatalf("superseded a1: decline=%d/%s result=%d/%s", stD, bD, stR, bR)
	}

	// 4. 100x concurrent replay on PostgreSQL.
	evsBeforeReplay, _ := repo.ListEventsByJob(ctx, jSup)
	var wg sync.WaitGroup
	codes := make([]int, 100)
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			c, _ := pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, jSup, p2.Assignment.AttemptID),
				fmt.Sprintf(`{"lease_token":%q,"worker_id":"w2","reason":"memory"}`, p2.Assignment.LeaseToken))
			codes[idx] = c
		}(i)
	}
	wg.Wait()
	ok, stale := 0, 0
	for _, c := range codes {
		if c == 200 {
			ok++
		} else if c == 409 {
			stale++
		} else {
			t.Fatalf("unexpected status %d", c)
		}
	}
	if ok != 1 || stale != 99 {
		t.Fatalf("pg 100x replay: ok=%d stale=%d", ok, stale)
	}
	evsAfterReplay, _ := repo.ListEventsByJob(ctx, jSup)
	if len(evsAfterReplay) != len(evsBeforeReplay)+1 {
		t.Fatalf("pg 100x replay wrote %d events, want 1", len(evsAfterReplay)-len(evsBeforeReplay))
	}
}

// Attack 5a, 5b, 5c on PostgreSQL: differential against admission across fifo_pull and round_robin
// (own arm and fallback arms), undelivered attempt used-attempts count, and os-only byte identity.
func TestPostgres_AuditV23d2a_Attack5_PollResourceCheck(t *testing.T) {
	_, pool, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	memCfg := domain.MemoryHeadroom{Configured: true, ReservePercent: 10, MinFreeReserveMB: 1024}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(memCfg, time.Minute, time.Hour)

	n1 := storagetest.NodeTestID(1)
	totalBytes := int64(8192 * domain.MiB)
	telInterval := 12 * time.Second
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: n1, DisplayName: "n1", ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &totalBytes},
	}, storagetest.NodeTestPolicy, telInterval); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordNodeTelemetry(ctx, n1, domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(99), Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(6144 * domain.MiB)},
	}, telInterval); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w1", Version: "1", TotalSlots: 4, SupportedTasks: []string{"echo"}, NodeID: &n1, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w_other", Version: "1", TotalSlots: 1, SupportedTasks: []string{"echo"}, NodeID: &n1, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}

	wantReserve := memCfg.ReserveMB(totalBytes) // max(8192*10%=819, 1024) = 1024
	if wantReserve != 1024 {
		t.Fatalf("unexpected reserve %d", wantReserve)
	}

	// 5a: fifo_pull and round_robin (own arm + both fallback arms).
	for _, tc := range []struct {
		name   string
		policy string
		setup  func(jobID string)
	}{
		{name: "fifo_pull", policy: domain.DispatchPolicyFifoPull},
		{name: "round_robin_own_arm", policy: domain.DispatchPolicyRoundRobin, setup: func(jobID string) {
			if err := repo.RecordPoll(ctx, "w1"); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.AssignQueuedJobs(ctx, storage.AssignParams{
				AcceptWindow: 5 * time.Second, WorkerTimeout: 10 * time.Second, BatchLimit: 50, MaxLapses: 3,
				Memory: memCfg, Cooldown: time.Minute,
			}); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "round_robin_fallback_lapses", policy: domain.DispatchPolicyRoundRobin, setup: func(jobID string) {
			if err := repo.RecordPoll(ctx, "w1"); err != nil {
				panic(err)
			}
			if _, err := pool.Exec(ctx, `UPDATE jobs SET assigned_worker_id = 'w_other', assigned_at = clock_timestamp() - interval '20 seconds', assignment_expires_at = clock_timestamp() - interval '10 seconds', assignment_lapses = 3 WHERE id = $1`, jobID); err != nil {
				panic(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := svc.SetDispatchPolicy(tc.policy); err != nil {
				t.Fatal(err)
			}
			j, err := svc.SubmitJobWithRequirements(ctx, "echo", []byte(`{"message":"x"}`), 60, 3, &domain.Requirements{MemoryMB: i64p(512)})
			if err != nil {
				t.Fatal(err)
			}
			if tc.setup != nil {
				tc.setup(j.ID)
			}
			a, err := svc.PollWork(ctx, "w1")
			if err != nil {
				t.Fatalf("PollWork: %v", err)
			}
			if a.ResourceCheck == nil || a.ResourceCheck.MemoryReserveMB != wantReserve || a.ResourceCheck.TelemetryIntervalMS != 12000 {
				t.Fatalf("resource_check = %+v, want reserve=%d interval=12000", a.ResourceCheck, wantReserve)
			}
			// Verify DB attempt row snapshot.
			var dbNodeID *string
			var dbDemand *int64
			if err := pool.QueryRow(ctx, `SELECT node_id, demand_memory_mb::bigint FROM attempts WHERE id = $1`, a.AttemptID).Scan(&dbNodeID, &dbDemand); err != nil {
				t.Fatal(err)
			}
			if dbNodeID == nil || *dbNodeID != n1 || dbDemand == nil || *dbDemand != 512 {
				t.Fatalf("DB attempt snapshot node=%v demand=%v, want %s/512", dbNodeID, dbDemand, n1)
			}
			// Finish attempt.
			if _, err := svc.CommitResult(ctx, j.ID, a.AttemptID, a.LeaseToken, "w1", 0, "ok", "", ""); err != nil {
				t.Fatal(err)
			}
		})
	}

	// 5a age fallback arm via ClaimForPoll (AgeArmOpen: true).
	jAge, err := svc.SubmitJobWithRequirements(ctx, "echo", []byte(`{"message":"age"}`), 60, 3, &domain.Requirements{MemoryMB: i64p(512)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE jobs SET created_at = clock_timestamp() - interval '1 hour', updated_at = clock_timestamp() - interval '1 hour' WHERE id = $1`, jAge.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE assignment_pass_state SET last_completed_at = clock_timestamp() - interval '1 hour' WHERE singleton`); err != nil {
		t.Fatal(err)
	}
	claimAge, err := repo.ClaimForPoll(ctx, "w1", storage.ClaimOptions{
		MaxLapses: 3, FallbackAge: 30 * time.Second, AgeArmOpen: true,
		Memory: memCfg, Cooldown: time.Minute, WorkerTimeout: 10 * time.Second, BatchLimit: 50,
	})
	if err != nil {
		t.Fatalf("ClaimForPoll age arm: %v", err)
	}
	if claimAge.FallbackReason != "age" || claimAge.Attempt.NodeID == nil || *claimAge.Attempt.NodeID != n1 || claimAge.Attempt.DemandMemoryMB == nil || *claimAge.Attempt.DemandMemoryMB != 512 {
		t.Fatalf("age arm snapshot mismatch: %+v", claimAge)
	}
	_, _ = svc.CommitResult(ctx, jAge.ID, claimAge.Attempt.ID, claimAge.Attempt.LeaseToken, "w1", 0, "ok", "", "")

	// 5c: os-only job has nil Requirements and nil ResourceCheck in WorkAssignment.
	_ = svc.SetDispatchPolicy(domain.DispatchPolicyFifoPull)
	osStr := "linux"
	jOS, err := svc.SubmitJobWithRequirements(ctx, "echo", []byte(`{"message":"x"}`), 60, 3, &domain.Requirements{OS: &osStr})
	if err != nil {
		t.Fatal(err)
	}
	aOS, err := svc.PollWork(ctx, "w1")
	if err != nil {
		t.Fatal(err)
	}
	if aOS.Requirements != nil || aOS.ResourceCheck != nil {
		t.Fatalf("os-only assignment leaked requirements/resource_check: %+v", aOS)
	}
	_, _ = svc.CommitResult(ctx, jOS.ID, aOS.AttemptID, aOS.LeaseToken, "w1", 0, "ok", "", "")
}

// Attack 6 (PostgreSQL): Non-local-only coordinator restarted against a DB holding nodes.
func TestPostgres_AuditV23d2a_Attack6_NonLocalOnlyExposure(t *testing.T) {
	_, _, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)

	secretNode := storagetest.NodeTestID(42)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: secretNode, DisplayName: "secret", ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(4096 * domain.MiB)},
	}, storagetest.NodeTestPolicy, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordNodeTelemetry(ctx, secretNode, domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(98), Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(3072 * domain.MiB)},
	}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w1", Version: "1", TotalSlots: 1, SupportedTasks: []string{"echo"}, NodeID: &secretNode, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}

	pubTS := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(false)).Handler())
	defer pubTS.Close()

	st, wb := pgDoReq(t, http.MethodGet, pubTS.URL+"/v1/workers", "")
	if st != 200 || strings.Contains(wb, secretNode) || strings.Contains(wb, `"node_id"`) {
		t.Fatalf("GET /v1/workers leaked node_id: %d %s", st, wb)
	}
	st, sb := pgDoReq(t, http.MethodPost, pubTS.URL+"/v1/jobs",
		`{"task_type":"echo","payload":{"message":"x"},"requirements":{"memory_mb":99999}}`)
	if st != 201 || strings.Contains(sb, secretNode) {
		t.Fatalf("201 leaked node_id or failed: %d %s", st, sb)
	}
}

// Attack 9: Cap (1, 2, 20; out-of-range 0, 21) and cool-down wiring from config over HTTP + PostgreSQL.
func TestPostgres_AuditV23d2a_Attack9_CapAndCooldownWiring(t *testing.T) {
	// Config validation agrees with SetMaxDeclines on 1..20.
	for _, bad := range []string{"0", "21", "-1"} {
		t.Setenv("MINICLOUD_PLACEMENT_MAX_DECLINES", bad)
		if _, err := config.LoadCoordinatorConfig(); err == nil {
			t.Fatalf("LoadCoordinatorConfig accepted MAX_DECLINES=%s", bad)
		}
	}

	_, pool, repo := newPostgresPlacementHarnessWith(t)
	ctx := context.Background()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	for _, badN := range []int{0, 21, -1} {
		if err := svc.SetMaxDeclines(badN); err == nil {
			t.Fatalf("SetMaxDeclines accepted %d", badN)
		}
	}

	n1 := storagetest.NodeTestID(1)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: n1, DisplayName: "n1", ContractVersion: domain.ContractVersion, AgentVersion: "v1.0.0",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: i64p(8192 * domain.MiB)},
	}, storagetest.NodeTestPolicy, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordNodeTelemetry(ctx, n1, domain.NodeTelemetryReport{
		ContractVersion: domain.ContractVersion, SessionID: storagetest.NodeTestID(99), Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: i64p(6144 * domain.MiB)},
	}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w1", Version: "1", TotalSlots: 2, SupportedTasks: []string{"echo"}, NodeID: &n1, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}

	for _, capVal := range []int{1, 2, 20} {
		t.Run(fmt.Sprintf("cap_%d", capVal), func(t *testing.T) {
			t.Setenv("MINICLOUD_PLACEMENT_MAX_DECLINES", fmt.Sprintf("%d", capVal))
			t.Setenv("MINICLOUD_PLACEMENT_DECLINE_COOLDOWN", "7m")
			cfg, err := config.LoadCoordinatorConfig()
			if err != nil {
				t.Fatalf("LoadCoordinatorConfig(%d): %v", capVal, err)
			}
			svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, cfg.PlacementDeclineCooldown, cfg.PlacementUnplaceableTimeout)
			if err := svc.SetMaxDeclines(cfg.PlacementMaxDeclines); err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true)).Handler())
			defer ts.Close()

			st, sb := pgDoReq(t, http.MethodPost, ts.URL+"/v1/jobs",
				`{"task_type":"echo","payload":{"message":"x"},"max_attempts":3,"requirements":{"memory_mb":512}}`)
			if st != 201 {
				t.Fatalf("submit: %d %s", st, sb)
			}
			var j struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal([]byte(sb), &j)

			for d := 1; d <= capVal; d++ {
				if d > 1 {
					// Clear cool-down in DB so we can drive all capVal declines over HTTP quickly.
					if _, err := pool.Exec(ctx, `UPDATE attempts SET finished_at = clock_timestamp() - interval '10 minutes' WHERE job_id = $1 AND state = 'DECLINED'`, j.ID); err != nil {
						t.Fatal(err)
					}
				}
				st, pb := pgDoReq(t, http.MethodPost, ts.URL+"/v1/workers/w1/poll", "")
				if st != 200 {
					t.Fatalf("d=%d poll: %d %s", d, st, pb)
				}
				var p struct {
					Assignment struct {
						AttemptID  string `json:"attempt_id"`
						LeaseToken string `json:"lease_token"`
					} `json:"assignment"`
				}
				_ = json.Unmarshal([]byte(pb), &p)
				st, db := pgDoReq(t, http.MethodPost, fmt.Sprintf("%s/v1/jobs/%s/attempts/%s/decline", ts.URL, j.ID, p.Assignment.AttemptID),
					fmt.Sprintf(`{"lease_token":%q,"worker_id":"w1","reason":"probe_unknown"}`, p.Assignment.LeaseToken))
				if st != 200 {
					t.Fatalf("d=%d decline: %d %s", d, st, db)
				}
				if d < capVal && !strings.Contains(db, `"state":"QUEUED"`) {
					t.Fatalf("d=%d/%d expected QUEUED, got %s", d, capVal, db)
				}
				if d == capVal && !strings.Contains(db, `"state":"FAILED"`) {
					t.Fatalf("d=%d/%d expected FAILED at cap, got %s", d, capVal, db)
				}
				// Verify cool-down 7m in JOB_DECLINED event (cooldown_until - ev.CreatedAt == 7m).
				evs, _ := repo.ListEventsByJob(ctx, j.ID)
				found := false
				for _, ev := range evs {
					if ev.EventType == domain.JobEventDeclined {
						if cuStr, ok := ev.Details["cooldown_until"].(string); ok {
							if cu, err := time.Parse(time.RFC3339Nano, cuStr); err == nil {
								diff := cu.Sub(ev.CreatedAt)
								if diff >= 6*time.Minute+59*time.Second && diff <= 7*time.Minute+1*time.Second {
									found = true
								}
							}
						}
					}
				}
				if !found {
					t.Fatalf("JOB_DECLINED missing 7m cool-down: %+v", evs)
				}
			}
			_, _ = svc.CancelJob(ctx, j.ID)
		})
	}
}
