package integration_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage/postgres"
)

// TestPostgresSubmit_InvalidUTF8NotStored: POST /v1/jobs with invalid UTF-8 anywhere is 400
// MALFORMED_JSON and writes no jobs row; valid non-ASCII is stored and read back byte for byte (C3b).
func TestPostgresSubmit_InvalidUTF8NotStored(t *testing.T) {
	_, pool, _ := setupPostgresTestSchema(t)
	svc := coordinator.NewPostgresService(postgres.NewRepository(pool), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	ts := httptest.NewServer(api.NewServer("127.0.0.1:0", svc).Handler())
	defer ts.Close()

	post := func(body string) (int, string) {
		resp, err := http.Post(ts.URL+"/v1/jobs", "application/json", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	jobRows := func() int {
		var n int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM jobs`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	for name, body := range map[string]string{
		"payload":   "{\"task_type\":\"echo\",\"payload\":{\"message\":\"bad\xffbyte\"}}",
		"task_type": "{\"task_type\":\"ec\xffho\",\"payload\":{}}",
	} {
		st, b := post(body)
		if st != http.StatusBadRequest || !strings.Contains(b, `"MALFORMED_JSON"`) {
			t.Errorf("%s: got %d %s, want 400 MALFORMED_JSON", name, st, b)
		}
		if n := jobRows(); n != 0 {
			t.Fatalf("%s: %d jobs rows after a rejected submit, want 0", name, n)
		}
	}

	// Positive control: valid non-ASCII is accepted, stored and returned with its bytes intact.
	payload := `{"m":["é","日本"]}`
	st, b := post(`{"task_type":"echo","payload":` + payload + `}`)
	if st != http.StatusCreated {
		t.Fatalf("non-ASCII submit: %d %s", st, b)
	}
	var job struct{ ID string }
	if err := json.Unmarshal([]byte(b), &job); err != nil || job.ID == "" {
		t.Fatalf("decode submit response %q: %v", b, err)
	}
	var stored []byte
	if err := pool.QueryRow(t.Context(), `SELECT payload FROM jobs WHERE id=$1`, job.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if string(stored) != payload || jobRows() != 1 {
		t.Fatalf("stored payload %q (rows %d), want %q (rows 1)", stored, jobRows(), payload)
	}
}
