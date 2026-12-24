package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

const adminUsage = `Usage:
  mc admin client create <name> [--scopes jobs:submit,jobs:read,jobs:cancel]
  mc admin client list
  mc admin client revoke <client_id>
  mc admin token create --client <name> [--expires 2160h]
  mc admin token list
  mc admin token revoke <token_id>
  mc admin enroll-token create [--node <node_id>] [--expires 1h]
  mc admin enroll-token revoke <token_id>
  mc admin node list
  mc admin node approve <node_id> [--fingerprint sha256:... [--yes]]
  mc admin node revoke <node_id>
  mc admin worker drain <worker_id> [--wait [--timeout 10m]]
  mc admin worker undrain <worker_id>
  mc admin audit [--since 24h] [--limit 100] [--after-id <n>] [--json]`

// maxTokenExpiry is storage.MaxTokenExpiry (OD-42 A); the coordinator enforces it too.
const maxTokenExpiry = 8760 * time.Hour

// handleAdmin runs `mc admin ...` against the admin routes (ADR-0025 Section 5.4). Only `token
// create` ever prints a raw token, once, alone on stdout.
func handleAdmin(args []string) {
	if len(args) >= 1 && args[0] == "audit" {
		if err := adminAudit(args[1:]); err != nil {
			fmt.Fprintf(stderr, "Error: %v\n", err)
			exitFunc(1)
		}
		return
	}
	if len(args) < 2 {
		fmt.Fprintln(stderr, adminUsage)
		exitFunc(1)
		return
	}
	var err error
	switch args[0] + " " + args[1] {
	case "client create":
		err = adminClientCreate(args[2:])
	case "client list":
		err = adminList("/v1/admin/clients", "clients", "ID\tNAME\tSCOPES\tCREATED\tDISABLED",
			func(m map[string]any) []any {
				return []any{m["id"], m["name"], m["scopes"], m["created_at"], orDash(m["disabled_at"])}
			})
	case "client revoke":
		err = adminPost(args[2:], "/v1/admin/clients/%s/disable", "client disabled")
	case "token create":
		err = adminTokenCreate(args[2:])
	case "token list":
		err = adminList("/v1/admin/tokens", "tokens", "ID\tCLIENT\tCREATED\tEXPIRES\tREVOKED",
			func(m map[string]any) []any {
				return []any{m["id"], m["client_id"], m["created_at"], m["expires_at"], orDash(m["revoked_at"])}
			})
	case "token revoke":
		err = adminPost(args[2:], "/v1/admin/tokens/%s/revoke", "token revoked")
	case "enroll-token create":
		err = adminEnrollTokenCreate(args[2:])
	case "enroll-token revoke":
		err = adminPost(args[2:], "/v1/admin/enroll-tokens/%s/revoke", "enrollment token revoked")
	case "node list":
		if len(args) != 2 {
			err = fmt.Errorf("bad arguments\n%s", adminUsage)
		} else {
			err = adminNodeList()
		}
	case "node approve":
		err = adminNodeApprove(args[2:])
	case "worker drain":
		err = adminWorkerDrain(args[2:])
	case "worker undrain":
		err = adminPost(args[2:], "/v1/admin/workers/%s/undrain", "worker undrained")
	case "node revoke":
		err = adminPost(args[2:], "/v1/admin/nodes/%s/revoke", "node revoked")
	default:
		fmt.Fprintln(stderr, adminUsage)
		exitFunc(1)
		return
	}
	finish(err)
}

// finish reports a command's error and exits; nil does nothing.
func finish(err error) {
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		if errors.Is(err, errDrainWaitTimeout) {
			exitFunc(exitDrainWaitTimeout)
			return
		}
		exitFunc(1)
	}
}

func orDash(v any) any {
	if v == nil {
		return "-"
	}
	return v
}

// httpError is an answer outside 2xx.
type httpError struct {
	status int
	body   string // sanitized
}

func (e *httpError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.status, e.body) }

// answered reports whether err is an HTTP answer with one of the statuses.
func answered(err error, statuses ...int) bool {
	var he *httpError
	return errors.As(err, &he) && slices.Contains(statuses, he.status)
}

// adminDo sends one admin request and returns the body of a 2xx answer.
func adminDo(method, path string, body any) ([]byte, error) {
	coordURL := getCoordinatorURL()
	url := pki.FirstCoordinatorURL(coordURL) + path
	c, err := client(coordURL)
	if err != nil {
		return nil, err
	}
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		return nil, &httpError{resp.StatusCode, sanitize(string(out))}
	}
	return out, nil
}

func adminClientCreate(args []string) error {
	fs := flag.NewFlagSet("admin client create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	scopes := fs.String("scopes", "", "comma-separated scopes (default jobs:submit,jobs:read,jobs:cancel)")
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("a client name is required\n%s", adminUsage)
	}
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return fmt.Errorf("bad arguments\n%s", adminUsage)
	}
	req := map[string]any{"name": args[0]}
	if *scopes != "" {
		req["scopes"] = strings.Split(*scopes, ",")
	}
	out, err := adminDo("POST", "/v1/admin/clients", req)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, sanitizeJSON(string(out)))
	return nil
}

func adminTokenCreate(args []string) error {
	fs := flag.NewFlagSet("admin token create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	clientName := fs.String("client", "", "client name (required)")
	expires := fs.Duration("expires", 90*24*time.Hour, "token lifetime, at most 8760h (1 year)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *clientName == "" {
		return fmt.Errorf("--client is required\n%s", adminUsage)
	}
	if *expires <= 0 || *expires > maxTokenExpiry {
		return fmt.Errorf("--expires must be above 0 and at most 8760h (1 year)")
	}
	out, err := adminDo("POST", "/v1/admin/tokens", map[string]any{"client": *clientName, "expires": expires.String()})
	if err != nil {
		return err
	}
	var res struct {
		ID        string `json:"id"`
		ExpiresAt string `json:"expires_at"`
		Token     string `json:"token"`
	}
	if err := json.Unmarshal(out, &res); err != nil || res.Token == "" {
		return fmt.Errorf("unexpected reply from the coordinator")
	}
	fmt.Fprintf(stderr, "token %s for client %s, expires %s; shown once, store it now (mode 0600)\n",
		sanitize(res.ID), sanitize(*clientName), sanitize(res.ExpiresAt))
	fmt.Fprintln(stdout, res.Token)
	return nil
}

func adminPost(args []string, pathFmt, done string) error {
	if len(args) != 1 || !validID(args[0]) {
		return fmt.Errorf("exactly one id is required\n%s", adminUsage)
	}
	if _, err := adminDo("POST", fmt.Sprintf(pathFmt, args[0]), nil); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s: %s\n", done, args[0])
	return nil
}

// validID keeps a path segment to the coordinator's identifier characters.
func validID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	return strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") == ""
}

func adminList(path, key, header string, row func(map[string]any) []any) error {
	out, err := adminDo("GET", path, nil)
	if err != nil {
		return err
	}
	var res map[string][]map[string]any
	if err := json.Unmarshal(out, &res); err != nil {
		return fmt.Errorf("unexpected reply from the coordinator")
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, header)
	for _, m := range res[key] {
		cells := row(m)
		parts := make([]string, len(cells))
		for i, c := range cells {
			parts[i] = sanitize(fmt.Sprint(c))
		}
		fmt.Fprintln(w, strings.Join(parts, "\t"))
	}
	return w.Flush()
}

// adminAudit lists audit events newest first, or oldest first with --after-id (GET /v1/admin/audit,
// ADR-0025 Section 9, ADR-0028 Section 20.2).
func adminAudit(args []string) error {
	fs := flag.NewFlagSet("admin audit", flag.ContinueOnError)
	fs.SetOutput(stderr)
	since := fs.Duration("since", 0, "only events newer than this, such as 24h (0: all)")
	limit := fs.Int("limit", 100, "at most this many events, 1..1000")
	afterID := fs.Int64("after-id", 0, "only events with id > this, oldest first")
	jsonOut := fs.Bool("json", false, "output raw JSON")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return fmt.Errorf("bad arguments\n%s", adminUsage)
	}
	hasAfterID := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "after-id" {
			hasAfterID = true
		}
	})
	if *since < 0 || *limit < 1 || *limit > 1000 || (hasAfterID && *afterID < 0) {
		return fmt.Errorf("--since must be 0 or more, --limit 1..1000, and --after-id 0 or more")
	}
	q := url.Values{"since": {since.String()}, "limit": {strconv.Itoa(*limit)}}
	if hasAfterID {
		q.Set("after_id", strconv.FormatInt(*afterID, 10))
	}
	path := "/v1/admin/audit?" + q.Encode()
	if *jsonOut {
		out, err := adminDo("GET", path, nil)
		if err != nil {
			return err
		}
		if len(out) > 0 && out[len(out)-1] != '\n' {
			out = append(out, '\n')
		}
		_, err = stdout.Write(out)
		return err
	}
	return adminList(path, "events", "AT\tEVENT\tACTOR\tTARGET\tDETAILS",
		func(m map[string]any) []any {
			details, _ := json.Marshal(m["details"])
			return []any{m["at"], m["event"], fmt.Sprint(m["actor_kind"], ":", m["actor_id"]), m["target"], string(details)}
		})
}

// exitDrainWaitTimeout is the exit code of `worker drain --wait` when --timeout passes first: the drain
// itself is in place, the worker still runs attempts (any other failure exits 1).
const exitDrainWaitTimeout = 2

var errDrainWaitTimeout = errors.New("timed out waiting for the worker to become idle; the drain stays in place")

// drainPollInterval is how often `worker drain --wait` reads GET /v1/workers.
var drainPollInterval = time.Second

// adminWorkerDrain drains a worker (ADR-0026 Section 7.2). With --wait it then reads GET /v1/workers
// until the worker is DRAINING with available_slots == total_slots (no running attempt) or --timeout.
func adminWorkerDrain(args []string) error {
	fs := flag.NewFlagSet("admin worker drain", flag.ContinueOnError)
	fs.SetOutput(stderr)
	wait := fs.Bool("wait", false, "wait until the worker runs no attempt")
	timeout := fs.Duration("timeout", 10*time.Minute, "with --wait: give up after this long (exit 2)")
	if len(args) < 1 || strings.HasPrefix(args[0], "-") {
		return fmt.Errorf("exactly one id is required\n%s", adminUsage)
	}
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 || *timeout <= 0 {
		return fmt.Errorf("bad arguments\n%s", adminUsage)
	}
	id := args[0]
	if err := adminPost([]string{id}, "/v1/admin/workers/%s/drain", "worker drained"); err != nil || !*wait {
		return err
	}
	deadline := time.Now().Add(*timeout)
	for {
		out, err := adminDo("GET", "/v1/workers", nil)
		if err != nil {
			return err
		}
		var res struct {
			Workers []struct {
				ID             string `json:"id"`
				Status         string `json:"status"`
				TotalSlots     int    `json:"total_slots"`
				AvailableSlots int    `json:"available_slots"`
			} `json:"workers"`
		}
		if err := json.Unmarshal(out, &res); err != nil {
			return fmt.Errorf("unexpected reply from the coordinator")
		}
		for _, w := range res.Workers {
			if w.ID != id {
				continue
			}
			if w.Status != "DRAINING" {
				return fmt.Errorf("worker %s is %s, no longer draining (undrained by someone else?)", id, sanitize(w.Status))
			}
			if w.AvailableSlots == w.TotalSlots {
				fmt.Fprintf(stdout, "worker drained and idle: %s\n", id)
				return nil
			}
		}
		if !time.Now().Before(deadline) {
			return errDrainWaitTimeout
		}
		time.Sleep(min(drainPollInterval, time.Until(deadline)))
	}
}
