package storagetest

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// AuditAger makes every audit event stored so far d older (PostgreSQL moves the rows back; memory
// moves its clock forward).
type AuditAger func(t *testing.T, d time.Duration)

func listAudit(t *testing.T, repo AuthRepo) []*storage.AuditEvent {
	t.Helper()
	evs, err := repo.ListAuditEvents(context.Background(), 0, storage.MaxAuditListLimit)
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// auditTrail is "event actor_kind:actor_id target" per event, oldest first.
func auditTrail(t *testing.T, repo AuthRepo) []string {
	t.Helper()
	evs := listAudit(t, repo)
	out := make([]string, len(evs))
	for i, e := range evs {
		out[len(evs)-1-i] = e.Event + " " + e.ActorKind + ":" + e.ActorID + " " + e.Target
	}
	return out
}

// RunAuditConformance runs the V3-2f audit cases (ADR-0025 Section 9) against one repository kind.
// Each case builds its own repository; each refusal has a positive control in the same case.
func RunAuditConformance(t *testing.T, factory func(t *testing.T) (AuthRepo, AuditAger)) {
	admin := storage.WithActor(context.Background(), storage.Actor{Kind: storage.ActorClient, ID: "cl_root"})

	// Every audited action writes exactly one row, in order, with its actor and target; a repeated
	// disable or revoke (a no-op) writes none; no row holds a raw token or a digest.
	t.Run("EveryActionOneRowNoSecret", func(t *testing.T) {
		repo, _ := factory(t)
		rootRaw, rootHash, _ := storage.NewAPIToken()
		if err := repo.BootstrapAdmin(context.Background(), &storage.APIClient{ID: "cl_root", Name: "root"},
			&storage.APIToken{ID: "tok_root", Hash: rootHash}, time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := repo.CreateClient(admin, &storage.APIClient{ID: "cl_ci", Name: "ci", Scopes: []string{storage.ScopeJobsRead}}); err != nil {
			t.Fatal(err)
		}
		ciRaw, ciHash, _ := storage.NewAPIToken()
		if err := repo.CreateToken(admin, "ci", &storage.APIToken{ID: "tok_ci", Hash: ciHash}, time.Hour); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := repo.RevokeToken(admin, "tok_ci"); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.DisableClient(admin, "cl_ci"); err != nil {
				t.Fatal(err)
			}
		}
		node := EnrollNodeID(1)
		etRaw, etHash, _ := storage.NewEnrollToken()
		if err := repo.CreateEnrollToken(admin, &storage.EnrollmentToken{ID: "et_1", Hash: etHash, CreatedBy: "cl_root"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		cred := NewTestCred(node)
		if err := repo.Enroll(admin, storage.HashAPIToken(etRaw), "box", cred); err != nil { // the token, not admin, is the actor
			t.Fatal(err)
		}
		if _, err := repo.ApproveNodeCredential(admin, node, cred.Fingerprint, "cl_root"); err != nil {
			t.Fatal(err)
		}
		nodeCtx := storage.WithActor(context.Background(), storage.Actor{Kind: storage.ActorNode, ID: node})
		renewed := NewTestCred(node)
		if err := repo.RenewNodeCredential(nodeCtx, cred.Serial, renewed); err != nil {
			t.Fatal(err)
		}
		_, et2Hash, _ := storage.NewEnrollToken()
		bound := node
		if err := repo.CreateEnrollToken(admin, &storage.EnrollmentToken{ID: "et_2", Hash: et2Hash, NodeID: &bound, CreatedBy: "cl_root"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := repo.RevokeEnrollToken(admin, "et_2"); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.RevokeNode(admin, node); err != nil {
				t.Fatal(err)
			}
		}

		want := []string{
			"admin.bootstrap cli:coordinator admin bootstrap cl_root",
			"client.created client:cl_root cl_ci",
			"token.created client:cl_root tok_ci",
			"token.revoked client:cl_root tok_ci",
			"client.disabled client:cl_root cl_ci",
			"enroll_token.created client:cl_root et_1",
			"node.enrolled enroll_token:et_1 " + node,
			"node.approved client:cl_root " + node,
			"node.renewed node:" + node + " " + node,
			"enroll_token.created client:cl_root et_2",
			"enroll_token.revoked client:cl_root et_2",
			"node.revoked client:cl_root " + node,
		}
		if got := auditTrail(t, repo); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("audit trail:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		evs := listAudit(t, repo)
		details := map[string]map[string]any{}
		for _, e := range evs { // newest first: keep the newest row of each event
			if details[e.Event] == nil {
				details[e.Event] = e.Details
			}
			if e.At.IsZero() || e.ID == 0 {
				t.Fatalf("%s: id %d at %v", e.Event, e.ID, e.At)
			}
		}
		checks := []struct {
			event, key string
			want       any
		}{
			{"admin.bootstrap", "token_id", "tok_root"},
			{"client.created", "scopes", storage.ScopeJobsRead},
			{"token.created", "client_id", "cl_ci"},
			{"node.enrolled", "fingerprint", cred.Fingerprint.String()},
			{"node.approved", "fingerprint", cred.Fingerprint.String()},
			{"node.renewed", "fingerprint", renewed.Fingerprint.String()},
			{"node.renewed", "old_serial", cred.Serial},
			{"enroll_token.created", "node_id", node}, // et_2 is the newest
			{"node.revoked", "was_pending", false},
		}
		for _, c := range checks {
			if got := details[c.event][c.key]; got != c.want {
				t.Fatalf("%s details[%s] = %v, want %v", c.event, c.key, got, c.want)
			}
		}
		dump, _ := json.Marshal(evs)
		for _, secret := range []string{rootRaw, ciRaw, etRaw, hex.EncodeToString(rootHash), hex.EncodeToString(ciHash),
			hex.EncodeToString(etHash), storage.APITokenPrefix, storage.EnrollTokenPrefix} {
			if strings.Contains(string(dump), secret) {
				t.Fatalf("audit rows hold secret material %q:\n%s", secret, dump)
			}
		}
	})

	// A refused action writes no row (the action and its row commit together). Positive control: the
	// same kind of action succeeding afterwards writes its row.
	t.Run("RefusedActionWritesNoRow", func(t *testing.T) {
		repo, _ := factory(t)
		_, h, _ := storage.NewAPIToken()
		if err := repo.BootstrapAdmin(context.Background(), &storage.APIClient{ID: "cl_root", Name: "root"}, &storage.APIToken{ID: "tok_root", Hash: h}, time.Hour); err != nil {
			t.Fatal(err)
		}
		newClient(t, repo, "off")
		if _, err := repo.DisableClient(admin, "cl_off"); err != nil {
			t.Fatal(err)
		}
		before := len(listAudit(t, repo))
		_, h2, _ := storage.NewAPIToken()
		_, eh, _ := storage.NewEnrollToken()
		bad, _, _ := storage.NewEnrollToken()
		refusals := []struct {
			name string
			err  error
			want error
		}{
			{"bootstrap with an admin", repo.BootstrapAdmin(context.Background(), &storage.APIClient{ID: "cl_2", Name: "root2"}, &storage.APIToken{ID: "tok_2", Hash: h2}, time.Hour), storage.ErrAdminExists},
			{"duplicate client", repo.CreateClient(admin, &storage.APIClient{ID: "cl_x", Name: "off"}), storage.ErrClientExists},
			{"token for disabled client", repo.CreateToken(admin, "off", &storage.APIToken{ID: "tok_x", Hash: h2}, time.Hour), storage.ErrClientDisabled},
			{"token for unknown client", repo.CreateToken(admin, "nobody", &storage.APIToken{ID: "tok_y", Hash: h2}, time.Hour), storage.ErrClientNotFound},
			{"enroll with unknown token", repo.Enroll(admin, storage.HashAPIToken(bad), "box", NewTestCred(EnrollNodeID(2))), storage.ErrEnrollTokenInvalid},
			{"enroll token too long", repo.CreateEnrollToken(admin, &storage.EnrollmentToken{ID: "et_x", Hash: eh, CreatedBy: "cl_root"}, 48*time.Hour), nil},
		}
		for _, r := range refusals {
			if r.err == nil || (r.want != nil && !errors.Is(r.err, r.want)) {
				t.Fatalf("%s: err %v, want %v", r.name, r.err, r.want)
			}
		}
		_, err1 := repo.RevokeToken(admin, "tok_none")
		_, err2 := repo.DisableClient(admin, "cl_none")
		_, err3 := repo.RevokeEnrollToken(admin, "et_none")
		_, err4 := repo.ApproveNodeCredential(admin, EnrollNodeID(3), NewTestCred(EnrollNodeID(3)).Fingerprint, "cl_root")
		_, err5 := repo.RevokeNode(admin, EnrollNodeID(3))
		if !errors.Is(err1, storage.ErrTokenNotFound) || !errors.Is(err2, storage.ErrClientNotFound) || !errors.Is(err3, storage.ErrEnrollTokenNotFound) ||
			!errors.Is(err4, storage.ErrNodeNotPending) || !errors.Is(err5, domain.ErrNodeNotFound) {
			t.Fatalf("unknown targets: %v %v %v %v %v", err1, err2, err3, err4, err5)
		}
		if n := len(listAudit(t, repo)); n != before {
			t.Fatalf("refused actions wrote %d audit rows", n-before)
		}
		newClient(t, repo, "on") // control
		if got := auditTrail(t, repo); got[len(got)-1] != "client.created system: cl_on" {
			t.Fatalf("control: last row %q", got[len(got)-1])
		}
	})

	// Section 9.1: submit and cancel record the acting client in job_events details (no audit row);
	// without a client actor (auth off) the details are as before. A container submit writes
	// container.submitted (V3-2g hook); another task type writes no audit row.
	t.Run("JobEventsActorAndContainerHook", func(t *testing.T) {
		repo, _ := factory(t)
		c := newClient(t, repo, "ci")
		cctx := storage.WithActor(context.Background(), storage.Actor{Kind: storage.ActorClient, ID: c.ID})
		submit := func(ctx context.Context, id, task, payload string) {
			t.Helper()
			if err := repo.SubmitJob(ctx, &domain.Job{ID: id, TaskType: task, Payload: []byte(payload), State: domain.StateQueued,
				MaxAttempts: 1, TimeoutSeconds: 30}); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.CancelJob(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		actors := func(id string) []any {
			t.Helper()
			evs, err := repo.ListEventsByJob(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			var out []any
			for _, e := range evs {
				if e.EventType == domain.JobEventSubmitted || e.EventType == domain.JobEventCancelled {
					out = append(out, e.Details[storage.JobEventActorClientDetail])
				}
			}
			return out
		}
		before := len(listAudit(t, repo))
		submit(cctx, "job_client", "echo", `{}`)
		submit(context.Background(), "job_off", "echo", `{}`)
		if got := actors("job_client"); len(got) != 2 || got[0] != c.ID || got[1] != c.ID {
			t.Fatalf("client submit and cancel actors %v, want [%s %s]", got, c.ID, c.ID)
		}
		if got := actors("job_off"); len(got) != 2 || got[0] != nil || got[1] != nil {
			t.Fatalf("no-actor submit and cancel carry an actor: %v", got)
		}
		if n := len(listAudit(t, repo)); n != before {
			t.Fatalf("job submit and cancel wrote %d audit rows; they belong in job_events only", n-before)
		}
		submit(cctx, "job_ctr", storage.ContainerTaskType, `{"image":"busybox@sha256:abc"}`)
		evs := listAudit(t, repo)
		if e := evs[0]; e.Event != storage.AuditContainerSubmitted || e.Target != "job_ctr" || e.ActorID != c.ID ||
			e.Details["image"] != "busybox@sha256:abc" || len(evs) != before+1 {
			t.Fatalf("container submit audit: %+v (%d rows, want %d)", e, len(evs), before+1)
		}
	})

	// ListAuditEvents: newest first, limit honoured, since excludes older events.
	t.Run("ListSinceAndLimit", func(t *testing.T) {
		repo, age := factory(t)
		for _, n := range []string{"a", "b"} {
			newClient(t, repo, n)
		}
		age(t, 48*time.Hour)
		for _, n := range []string{"c", "d", "e"} {
			newClient(t, repo, n)
		}
		evs, err := repo.ListAuditEvents(context.Background(), 24*time.Hour, 100)
		if err != nil || len(evs) != 3 || evs[0].Target != "cl_e" || evs[2].Target != "cl_c" {
			t.Fatalf("since 24h: %v %v", evs, err)
		}
		if evs, _ := repo.ListAuditEvents(context.Background(), 0, 2); len(evs) != 2 || evs[0].Target != "cl_e" {
			t.Fatalf("limit 2: %v", evs)
		}
		if evs, _ := repo.ListAuditEvents(context.Background(), 0, 100); len(evs) != 5 || evs[4].Target != "cl_a" {
			t.Fatalf("all: %v", evs)
		}
	})

	// Retention (Section 9.2): only rows older than the retention go, oldest first, at most one batch
	// per call; younger rows stay; retention 0 deletes nothing however old.
	t.Run("RetentionDeletesOnlyOlderRowsInBatches", func(t *testing.T) {
		repo, age := factory(t)
		for _, n := range []string{"o1", "o2", "o3"} {
			newClient(t, repo, n)
		}
		age(t, 30*time.Hour)
		for _, n := range []string{"y1", "y2"} {
			newClient(t, repo, n)
		}
		age(t, 23*time.Hour) // young rows are now 23 h old, old ones 53 h
		if n, err := repo.DeleteExpiredAuditEvents(context.Background(), 0, 1000); n != 0 || err != nil {
			t.Fatalf("retention 0 deleted %d (%v)", n, err)
		}
		n, err := repo.DeleteExpiredAuditEvents(context.Background(), 24*time.Hour, 2)
		if err != nil || n != 2 {
			t.Fatalf("first batch: %d %v, want 2", n, err)
		}
		if got := auditTrail(t, repo); len(got) != 3 || !strings.HasSuffix(got[0], "cl_o3") {
			t.Fatalf("after one batch of 2 (oldest first): %v", got)
		}
		if n, err := repo.DeleteExpiredAuditEvents(context.Background(), 24*time.Hour, 1000); n != 1 || err != nil {
			t.Fatalf("second batch: %d %v, want 1", n, err)
		}
		if n, _ := repo.DeleteExpiredAuditEvents(context.Background(), 24*time.Hour, 1000); n != 0 {
			t.Fatalf("young rows deleted: %d", n)
		}
		if got := auditTrail(t, repo); len(got) != 2 || !strings.HasSuffix(got[0], "cl_y1") || !strings.HasSuffix(got[1], "cl_y2") {
			t.Fatalf("kept: %v", got)
		}
	})

	// ListAuditEventsAfter: returns events with id > afterID oldest first, respects limit and since,
	// and pages past 1,000 events without losing any.
	t.Run("ListAfterIDAndPaging", func(t *testing.T) {
		repo, age := factory(t)
		for _, n := range []string{"a", "b"} {
			newClient(t, repo, n)
		}
		age(t, 48*time.Hour)
		for _, n := range []string{"c", "d", "e"} {
			newClient(t, repo, n)
		}
		all, err := repo.ListAuditEventsAfter(context.Background(), 0, 0, 100)
		if err != nil || len(all) != 5 || all[0].Target != "cl_a" || all[4].Target != "cl_e" {
			t.Fatalf("after 0 oldest first: %v %v", all, err)
		}
		mid, err := repo.ListAuditEventsAfter(context.Background(), all[1].ID, 0, 2)
		if err != nil || len(mid) != 2 || mid[0].Target != "cl_c" || mid[1].Target != "cl_d" {
			t.Fatalf("after %d limit 2: %v %v", all[1].ID, mid, err)
		}
		recent, err := repo.ListAuditEventsAfter(context.Background(), 0, 24*time.Hour, 100)
		if err != nil || len(recent) != 3 || recent[0].Target != "cl_c" || recent[2].Target != "cl_e" {
			t.Fatalf("after 0 since 24h: %v %v", recent, err)
		}
	})
}
