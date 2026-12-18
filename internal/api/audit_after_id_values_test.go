package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// TestAudit_AfterIDValues (V3-5i-audit): after_id is a non-negative int64. Negative, non-numeric,
// fractional, padded and out-of-range values answer 400; the int64 maximum answers 200 with no
// events; after_id=0 is oldest first, distinct from omitting it (newest first).
func TestAudit_AfterIDValues(t *testing.T) {
	e := newMTLSEnv(t)
	e.call(nil, e.admin, "POST", "/v1/admin/clients", `{"name":"c1"}`)
	e.call(nil, e.admin, "POST", "/v1/admin/clients", `{"name":"c2"}`)

	for _, q := range []string{"-1", "abc", "1.5", "1e3", "%201", "0x10", "9223372036854775808", "99999999999999999999999"} {
		if r := e.call(nil, e.admin, "GET", "/v1/admin/audit?after_id="+q, ""); r.status != http.StatusBadRequest {
			t.Errorf("after_id=%s: %d %s, want 400", q, r.status, r.body)
		}
	}

	ids := func(q string) []int64 {
		t.Helper()
		r := e.call(nil, e.admin, "GET", "/v1/admin/audit?"+q, "")
		if r.status != http.StatusOK {
			t.Fatalf("%s: %d %s", q, r.status, r.body)
		}
		var out struct{ Events []auditRow }
		if err := json.Unmarshal([]byte(r.body), &out); err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, ev := range out.Events {
			got = append(got, ev.ID)
		}
		return got
	}
	if got := ids("after_id=9223372036854775807"); len(got) != 0 {
		t.Errorf("after_id=max int64: %v, want none", got)
	}
	asc, desc := ids("after_id=0"), ids("limit=1000")
	if len(asc) != 3 || asc[0] >= asc[1] || asc[1] >= asc[2] {
		t.Errorf("after_id=0: %v, want 3 ids ascending", asc)
	}
	if len(desc) != 3 || desc[0] != asc[2] || desc[2] != asc[0] {
		t.Errorf("no after_id: %v, want %v reversed", desc, asc)
	}
	if got := ids("after_id=" + strconv.FormatInt(asc[0], 10)); len(got) != 2 || got[0] != asc[1] {
		t.Errorf("after_id=%d: %v, want strictly greater ids %v", asc[0], got, asc[1:])
	}
}

// TestAudit_AfterIDPagingWhileInserting (V3-5i-audit): paging with after_id=<last id> and limit=1000
// over more than 1,000 events, with new events written between pages, returns every event exactly
// once, oldest first.
func TestAudit_AfterIDPagingWhileInserting(t *testing.T) {
	e := newMTLSEnv(t)
	ctx := context.Background()
	add := func(prefix string, n int) {
		for i := range n {
			id := fmt.Sprintf("cl_%s_%04d", prefix, i)
			if err := e.repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsRead}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("pre", 1500)
	seen := map[int64]bool{}
	var cursor int64
	for page := 0; ; page++ {
		r := e.call(nil, e.admin, "GET", fmt.Sprintf("/v1/admin/audit?after_id=%d&limit=1000", cursor), "")
		var out struct{ Events []auditRow }
		if r.status != http.StatusOK || json.Unmarshal([]byte(r.body), &out) != nil {
			t.Fatalf("page %d: %d %s", page, r.status, r.body)
		}
		for _, ev := range out.Events {
			if ev.ID <= cursor || seen[ev.ID] {
				t.Fatalf("page %d: id %d after cursor %d (duplicate=%v)", page, ev.ID, cursor, seen[ev.ID])
			}
			seen[ev.ID], cursor = true, ev.ID
		}
		if page < 2 {
			add(fmt.Sprintf("mid%d", page), 700) // written while the puller is between pages
		}
		if len(out.Events) < 1000 && page >= 2 {
			break
		}
	}
	all, err := e.repo.ListAuditEventsAfter(ctx, 0, 0, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(all) || len(all) != 1+1500+1400 {
		t.Fatalf("paged %d events, repository holds %d, want %d", len(seen), len(all), 1+1500+1400)
	}
}
