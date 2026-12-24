package storagetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// RunJobListConformance checks ListJobs (V4-S1) on one repository kind: the owner filter, the order with
// equal times, pages without gaps or repeats, the state filter and the limit.
func RunJobListConformance(t *testing.T, factory func(t *testing.T) AuthRepo) {
	ctx := context.Background()
	repo := factory(t)
	a, b := newClient(t, repo, "a"), newClient(t, repo, "b")
	base := time.Date(2026, 12, 24, 10, 0, 0, 123456000, time.UTC)
	submit := func(id string, owner *string, state domain.JobState, at time.Time) {
		t.Helper()
		if err := repo.SubmitJob(ctx, &domain.Job{ID: id, TaskType: "echo", Payload: []byte(`{}`), State: state,
			MaxAttempts: 1, TimeoutSeconds: 30, CreatedAt: at, UpdatedAt: at, OwnerClientID: owner}); err != nil {
			t.Fatal(err)
		}
	}
	// 9 jobs of a in 3 groups that share a time; b and the ownerless jobs sit at the same times.
	var wantA []string
	for i := range 9 {
		at := base.Add(time.Duration(i/3) * time.Second)
		state := domain.StateQueued
		if i%4 == 0 {
			state = domain.StateSucceeded
		}
		submit(fmt.Sprintf("job_a%d", i), &a.ID, state, at)
		submit(fmt.Sprintf("job_b%d", i), &b.ID, domain.StateQueued, at)
		submit(fmt.Sprintf("job_n%d", i), nil, domain.StateQueued, at)
		wantA = append(wantA, fmt.Sprintf("job_a%d", i))
	}
	slices.Reverse(wantA) // newest first; equal times by id, highest first

	list := func(q storage.JobListQuery) []*storage.JobSummary {
		t.Helper()
		out, err := repo.ListJobs(ctx, q)
		if err != nil || out == nil {
			t.Fatalf("ListJobs(%+v) = %v, %v; want a non-nil list", q, out, err)
		}
		return out
	}
	ids := func(js []*storage.JobSummary) []string {
		out := []string{}
		for _, j := range js {
			out = append(out, j.ID)
		}
		return out
	}

	if got := ids(list(storage.JobListQuery{Owner: &a.ID, Limit: 200})); !slices.Equal(got, wantA) {
		t.Fatalf("jobs of a = %v, want %v", got, wantA)
	}
	if got := list(storage.JobListQuery{Owner: &a.ID, Limit: 1})[0]; got.TaskType != "echo" || !got.CreatedAt.Equal(base.Add(2*time.Second)) || got.State != domain.StateSucceeded {
		t.Fatalf("newest summary = %+v", got)
	}
	for _, size := range []int{1, 2, 4} { // every page border falls inside a group of equal times for some size
		var got []string
		q := storage.JobListQuery{Owner: &a.ID, Limit: size}
		for len(got) <= len(wantA) { // a page that repeats ends here too
			page := list(q)
			if len(page) == 0 {
				break
			}
			got = append(got, ids(page)...)
			last := page[len(page)-1]
			q.After = &storage.JobCursor{CreatedAt: last.CreatedAt, ID: last.ID}
		}
		if !slices.Equal(got, wantA) {
			t.Fatalf("pages of %d = %v, want %v", size, got, wantA)
		}
	}
	if got, want := ids(list(storage.JobListQuery{Owner: &a.ID, State: domain.StateSucceeded, Limit: 200})), []string{"job_a8", "job_a4", "job_a0"}; !slices.Equal(got, want) {
		t.Fatalf("SUCCEEDED of a = %v, want %v", got, want)
	}
	if got := ids(list(storage.JobListQuery{Limit: 200})); len(got) != 9 || got[0] != "job_n8" || got[8] != "job_n0" {
		t.Fatalf("zero query = %v, want the 9 ownerless jobs only", got)
	}
	if got := ids(list(storage.JobListQuery{Owner: &a.ID, AllOwners: true, Limit: 200})); len(got) != 27 {
		t.Fatalf("AllOwners = %d jobs, want 27", len(got))
	}
	nobody := "cl_nobody"
	if got := list(storage.JobListQuery{Owner: &nobody, Limit: 200}); len(got) != 0 {
		t.Fatalf("unknown owner = %v", ids(got))
	}
	// The state filter keeps the owner filter: a, b and nobody all have QUEUED jobs.
	for prefix, q := range map[string]storage.JobListQuery{"job_a": {Owner: &a.ID}, "job_b": {Owner: &b.ID}, "job_n": {}} {
		q.State, q.Limit = domain.StateQueued, 200
		got := ids(list(q))
		if len(got) == 0 || slices.ContainsFunc(got, func(id string) bool { return !strings.HasPrefix(id, prefix) }) {
			t.Fatalf("QUEUED jobs of %s* = %v", prefix, got)
		}
	}
	for _, n := range []int{-1, 0, storage.MaxJobPageSize + 1} {
		if _, err := repo.ListJobs(ctx, storage.JobListQuery{Limit: n}); !errors.Is(err, domain.ErrInvalidRequest) {
			t.Fatalf("limit %d: %v, want ErrInvalidRequest", n, err)
		}
	}
}
