package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

var (
	stdout   io.Writer = os.Stdout
	stderr   io.Writer = os.Stderr
	exitFunc           = os.Exit
)

func getCoordinatorURL() string {
	if url := os.Getenv("MINICLOUD_COORDINATOR_URL"); url != "" {
		return url
	}
	if saved.CoordinatorURL != "" {
		return saved.CoordinatorURL
	}
	return "http://127.0.0.1:8080"
}

const defaultHTTPTimeout = 30 * time.Second

func getHTTPTimeout() (time.Duration, error) {
	raw := os.Getenv("MINICLOUD_HTTP_TIMEOUT")
	if raw == "" {
		return defaultHTTPTimeout, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("MINICLOUD_HTTP_TIMEOUT must be a positive duration (got %q)", raw)
	}
	return d, nil
}

// client returns the HTTP client for coordURL (ADR-0025 Section 4.4): today's default client for an
// http URL without MINICLOUD_CA_FILE; for https, TLS 1.3 trusting only that CA, redirects refused, and
// the API token (pki.APITokenOr, Section 5.5) sent as a bearer token. coordURL may be an ordered list
// (ADR-0028 RA-6): requests are built on its first entry and sent to the entry that last worked.
func client(coordURL string) (*http.Client, error) {
	timeout, err := getHTTPTimeout()
	if err != nil {
		return nil, err
	}
	caFile, tokenFile := credentialFiles(coordURL)
	rt, err := pki.ClientTransport(coordURL, caFile)
	if err != nil {
		return nil, err
	}
	tok, err := pki.APITokenOr(rt != nil, tokenFile)
	if err != nil {
		return nil, err
	}
	if rt == nil {
		return &http.Client{Timeout: timeout}, nil
	}
	return &http.Client{Transport: pki.WithBearer(rt, tok), Timeout: timeout}, nil
}

func get(coordURL, path string) (*http.Response, error) {
	c, err := client(coordURL)
	if err != nil {
		return nil, err
	}
	return c.Get(pki.FirstCoordinatorURL(coordURL) + path)
}

func post(coordURL, path, contentType string, body io.Reader) (*http.Response, error) {
	c, err := client(coordURL)
	if err != nil {
		return nil, err
	}
	return c.Post(pki.FirstCoordinatorURL(coordURL)+path, contentType, body)
}

func main() { dispatch(os.Args[1:]) }

// dispatch runs one mc command line.
func dispatch(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(stdout, shortHelp)
		exitFunc(1)
		return
	}
	command, rest := args[0], args[1:]
	switch command {
	case "help", "-h", "--help":
		if len(rest) > 0 && rest[0] == "all" {
			fmt.Fprintln(stdout, newHelp+"\n\nOlder commands (they keep working):\n\n"+usageText)
			return
		}
		fmt.Fprintln(stdout, newHelp)
		return
	case "setup": // the one command that must work with a broken settings file
		finish(cmdSetup(rest))
		return
	}
	if err := loadSettings(); err != nil {
		finish(err)
		return
	}
	switch command {
	case "submit":
		handleSubmit(rest)
	case "get":
		handleGet(rest)
	case "attempts":
		handleAttempts(rest)
	case "workers":
		handleWorkers(rest)
	case "admin":
		handleAdmin(rest)
	default:
		if run, ok := commands()[command]; ok {
			opts := rest
			if i := slices.Index(rest, "--"); i >= 0 {
				opts = rest[:i] // what follows belongs to the job
			}
			if slices.Contains(opts, "--help") || slices.Contains(opts, "-h") {
				fmt.Fprintln(stdout, newHelp)
				return
			}
			finish(run(rest))
			return
		}
		finish(unknown("command", command, commandNames()))
	}
}

const usageText = `MiniCloud CLI (mc)

Usage:
  mc submit --task <type> --payload <json> [--timeout <sec>] [--max-attempts <num>]
  mc get <job_id>
  mc attempts <job_id>
  mc workers
  mc admin client create <name> [--scopes jobs:submit,jobs:read,...]
  mc admin client list | mc admin client revoke <client_id>
  mc admin token create --client <name> [--expires 2160h]   (prints the token once; at most 8760h)
  mc admin token list | mc admin token revoke <token_id>
  mc admin enroll-token create [--node <node_id>] [--expires 1h]   (prints the token once; at most 24h)
  mc admin enroll-token revoke <token_id>
  mc admin node list | mc admin node approve <node_id> | mc admin node revoke <node_id>
  mc admin worker drain <worker_id> [--wait [--timeout 10m]] | mc admin worker undrain <worker_id>

Environment Variables:
  MINICLOUD_COORDINATOR_URL   Coordinator HTTP API base URL (default: http://127.0.0.1:8080), or an
                              ordered comma-separated list of https URLs tried in turn
  MINICLOUD_CA_FILE           CA certificate for an https coordinator URL (required with https)
  MINICLOUD_TOKEN_FILE        file holding the API token (mode 0600, preferred); https only
  MINICLOUD_TOKEN             the API token itself, when no token file is set; https only
  MINICLOUD_HTTP_TIMEOUT      HTTP request/response timeout (default: 30s)`

func handleSubmit(args []string) {
	fs := flag.NewFlagSet("submit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	taskType := fs.String("task", "", "Allowlisted task type (echo, sleep, sha256_loop)")
	payload := fs.String("payload", "{}", "JSON payload string")
	timeoutSec := fs.Int("timeout", 60, "Task execution timeout in seconds")
	maxAttempts := fs.Int("max-attempts", 0, "Maximum execution attempts (0 = the coordinator's default, MINICLOUD_DEFAULT_MAX_ATTEMPTS)")
	coordURL := fs.String("coordinator-url", getCoordinatorURL(), "Coordinator URL, or an ordered comma-separated list of https URLs")

	if err := fs.Parse(args); err != nil {
		exitFunc(1)
		return
	}

	if *taskType == "" {
		fmt.Fprintln(stderr, "Error: --task is required")
		fs.Usage()
		exitFunc(1)
		return
	}

	if !json.Valid([]byte(*payload)) {
		fmt.Fprintln(stderr, "Error: --payload must be valid JSON")
		exitFunc(1)
		return
	}

	req := map[string]any{
		"task_type":       *taskType,
		"payload":         json.RawMessage(*payload),
		"timeout_seconds": *timeoutSec,
	}
	if *maxAttempts != 0 {
		req["max_attempts"] = *maxAttempts
	}
	reqBody, _ := json.Marshal(req)

	resp, err := post(*coordURL, "/v1/jobs", "application/json", bytes.NewReader(reqBody))
	if err != nil {
		fmt.Fprintf(stderr, "Error submitting job: %v\n", err)
		exitFunc(1)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusCreated {
		fmt.Fprintf(stderr, "Job submission failed (HTTP %d): %s\n", resp.StatusCode, sanitize(string(body)))
		exitFunc(1)
		return
	}

	var job domain.Job
	if err := json.Unmarshal(body, &job); err != nil {
		fmt.Fprintln(stdout, sanitizeJSON(string(body)))
		return
	}

	fmt.Fprintf(stdout, "Job Submitted Successfully!\n")
	fmt.Fprintf(stdout, "  ID:           %s\n", job.ID)
	fmt.Fprintf(stdout, "  Task:         %s\n", sanitize(job.TaskType))
	fmt.Fprintf(stdout, "  State:        %s\n", job.State)
	fmt.Fprintf(stdout, "  Max Attempts: %d\n", job.MaxAttempts)
}

func handleGet(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "Usage: mc get <job_id>")
		exitFunc(1)
		return
	}
	jobID := args[0]
	coordURL := getCoordinatorURL()

	resp, err := get(coordURL, "/v1/jobs/"+jobID)
	if err != nil {
		fmt.Fprintf(stderr, "Error querying job: %v\n", err)
		exitFunc(1)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "Query failed (HTTP %d): %s\n", resp.StatusCode, sanitize(string(body)))
		exitFunc(1)
		return
	}

	var job domain.Job
	if err := json.Unmarshal(body, &job); err != nil {
		fmt.Fprintln(stdout, sanitizeJSON(string(body)))
		return
	}

	printJob(coordURL, &job, "")
}

// printJob puts further before every line after the first of the job's output and error text. mc show
// indents them, so a job cannot print a line that looks like a field or a table row; mc get keeps the
// output it always had.
func printJob(coordURL string, job *domain.Job, further string) {
	text := func(s string) string { return strings.ReplaceAll(sanitize(s), "\n", "\n"+further) }
	fmt.Fprintf(stdout, "Job Details:\n")
	fmt.Fprintf(stdout, "  ID:           %s\n", cell(job.ID))
	fmt.Fprintf(stdout, "  Task:         %s\n", cell(job.TaskType))
	fmt.Fprintf(stdout, "  State:        %s\n", cell(string(job.State)))
	fmt.Fprintf(stdout, "  Attempt ID:   %s\n", cell(job.CurrentAttemptID))
	fmt.Fprintf(stdout, "  Created At:   %s\n", job.CreatedAt.Format(time.RFC3339))
	fmt.Fprintf(stdout, "  Updated At:   %s\n", job.UpdatedAt.Format(time.RFC3339))
	if job.Result != nil {
		fmt.Fprintf(stdout, "  Result:\n")
		fmt.Fprintf(stdout, "    Exit Code:  %d\n", job.Result.ExitCode)
		fmt.Fprintf(stdout, "    Output:     %s\n", text(job.Result.Output))
		if job.Result.Error != "" {
			fmt.Fprintf(stdout, "    Error:      %s\n", text(job.Result.Error))
		}
	}
	if job.State == domain.StateFailed || job.State == domain.StateCancelled || job.State == domain.StateRetrying {
		attempts, err := fetchAttempts(coordURL, job.ID)
		if err != nil {
			fmt.Fprintf(stdout, "  Failure:      attempt history unavailable (%v)\n", err)
			return
		}
		if lines := failureSummary(job, attempts); len(lines) > 0 {
			fmt.Fprintf(stdout, "  Failure:\n")
			for _, l := range lines {
				fmt.Fprintf(stdout, "    %s\n", strings.ReplaceAll(l, "\n", "\n"+further)) // sanitized already
			}
		}
	}
}

// fetchAttempts reads GET /v1/jobs/{id}/attempts.
func fetchAttempts(coordURL, jobID string) ([]*domain.Attempt, error) {
	resp, err := get(coordURL, "/v1/jobs/"+jobID+"/attempts")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var res struct {
		Attempts []*domain.Attempt `json:"attempts"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	return res.Attempts, nil
}

func handleAttempts(args []string) {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "Usage: mc attempts <job_id>")
		exitFunc(1)
		return
	}
	jobID := args[0]
	coordURL := getCoordinatorURL()

	resp, err := get(coordURL, "/v1/jobs/"+jobID+"/attempts")
	if err != nil {
		fmt.Fprintf(stderr, "Error querying attempts: %v\n", err)
		exitFunc(1)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "Query failed (HTTP %d): %s\n", resp.StatusCode, sanitize(string(body)))
		exitFunc(1)
		return
	}

	var res struct {
		JobID    string            `json:"job_id"`
		Attempts []*domain.Attempt `json:"attempts"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		fmt.Fprintln(stdout, sanitizeJSON(string(body)))
		return
	}

	printAttempts(res.JobID, res.Attempts)
}

func printAttempts(jobID string, attempts []*domain.Attempt) {
	fmt.Fprintf(stdout, "Attempts for Job %s (%d total):\n", cell(jobID), len(attempts))
	w := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NO\tATTEMPT ID\tWORKER\tSTATE\tCLASS\tEXIT\tSTARTED")
	for _, att := range attempts {
		fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%s\t%d\t%s\n",
			att.AttemptNo,
			cell(att.ID),
			cell(att.WorkerID),
			cell(string(att.State)),
			cell(string(att.ErrorClass)),
			att.ExitCode,
			att.StartedAt.Format("15:04:05"),
		)
	}
	_ = w.Flush()
}

func handleWorkers(args []string) {
	coordURL := getCoordinatorURL()
	resp, err := get(coordURL, "/v1/workers")
	if err != nil {
		fmt.Fprintf(stderr, "Error querying workers: %v\n", err)
		exitFunc(1)
		return
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "Query failed (HTTP %d): %s\n", resp.StatusCode, sanitize(string(body)))
		exitFunc(1)
		return
	}

	var res struct {
		Workers []*domain.Worker `json:"workers"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		fmt.Fprintln(stdout, sanitizeJSON(string(body)))
		return
	}

	fmt.Fprintf(stdout, "Registered Workers (%d total):\n", len(res.Workers))
	w := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "WORKER ID\tSTATUS\tAVAILABLE/TOTAL\tLAST HEARTBEAT\tTASKS")
	for _, worker := range res.Workers {
		tasks := make([]string, len(worker.SupportedTasks))
		for i, t := range worker.SupportedTasks {
			tasks[i] = sanitize(t)
		}
		fmt.Fprintf(w, "%s\t%s\t%d/%d\t%s\t%v\n",
			sanitize(worker.ID),
			worker.Status,
			worker.AvailableSlots,
			worker.TotalSlots,
			worker.LastHeartbeatAt.Format("15:04:05"),
			tasks,
		)
	}
	_ = w.Flush()
}
