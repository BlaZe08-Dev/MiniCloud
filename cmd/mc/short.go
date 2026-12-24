package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// The short commands (V4-S1). They use the same routes as the older commands plus GET /v1/jobs. What a
// caller may see is decided by the coordinator only; nothing here filters for security.

const shortHelp = `MiniCloud (mc). The six commands people need most:

  mc run echo hello     start a job
  mc list               your jobs, newest first
  mc show last          one job with its result
  mc stop last          stop a job
  mc machines           the machines that run jobs
  mc status             is everything well?

All commands: mc help        First time on this computer: mc setup`

const newHelp = `MiniCloud (mc)

Start here
  mc setup                                 save the coordinator address, CA file and token file
  mc status                                is everything well?

Jobs
  mc run echo <text>                       start a test job
  mc run sleep <time>                      wait, such as 5s
  mc run sha256_loop <text> [--times 1000] compute hashes
  mc run container <image@sha256:...> --memory 512MB -- <command> [arguments]
       options for every job: --memory 2GB, --timeout 10m (default 1m)
  mc list [--state failed] [--limit 20] [--after <cursor>] [--all]
  mc show <job>                            state, result and attempts
  mc wait <job>                            wait for the end; exit code 0 only if it succeeded
  mc stop <job>                            "last" shows the job and asks first

Machines (administrators; everybody with cluster:read sees the list)
  mc machines
  mc machines add                          print a single-use token for a new machine
  mc machines approve <machine>            shows the fingerprint and asks
  mc machines pause <machine> [--wait]     no new jobs; running ones finish
  mc machines resume <machine>
  mc machines remove <machine>             asks first; also takes a worker ID or the name

People (administrators)
  mc people add <name>                     prints the person's token once
  mc people remove <name>                  asks first; the only administrator: see --last-admin below
  mc history [--since 24h]                 who did what

<job> is "last" (your newest job), 4 or more of the last 12 characters of its ID from their start (cc36
for job_4_cc36fcb7c9f5), or the whole ID. <machine> is its ID or the first 4 or more characters.
--json gives JSON on status, list, show, machines and history. --yes answers the question in scripts;
to remove the only administrator that way, add --last-admin too.
Older commands (submit, get, attempts, workers, admin) and environment variables: mc help all`

func commands() map[string]func([]string) error {
	return map[string]func([]string) error{
		"status": cmdStatus, "run": cmdRun, "list": cmdList, "show": cmdShow, "wait": cmdWait, "stop": cmdStop,
		"machines": cmdMachines, "people": cmdPeople,
		"history": func(args []string) error { return adminAudit(append([]string{"--since", "24h"}, args...)) },
	}
}

func commandNames() []string {
	names := []string{"setup", "help", "submit", "get", "attempts", "workers", "admin"}
	for n := range commands() {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

// unknown is the error for a mistyped word: at most one suggestion, and nothing runs.
func unknown(kind, word string, known []string) error {
	best, bestDist := "", 3
	for _, k := range known {
		if d := distance(word, k); d < bestDist && d < len(k) {
			best, bestDist = k, d
		}
	}
	if best == "" {
		return fmt.Errorf("unknown %s %q; see mc help", kind, word)
	}
	return fmt.Errorf("unknown %s %q; did you mean %q? Nothing was done", kind, word, best)
}

// distance is the Levenshtein distance.
func distance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range len(a) {
		diag := row[0]
		row[0] = i + 1
		for j := range len(b) {
			d := diag
			if a[i] != b[j] {
				d = 1 + min(diag, row[j], row[j+1])
			}
			diag, row[j+1] = row[j+1], d
		}
	}
	return row[len(b)]
}

// parse reads options before, between and after the words. What follows "--" is returned untouched.
func parse(fl *flag.FlagSet, args []string) (words, after []string, err error) {
	fl.SetOutput(io.Discard)
	if i := slices.Index(args, "--"); i >= 0 {
		args, after = args[:i], args[i+1:]
	}
	for {
		if err := fl.Parse(args); err != nil {
			return nil, nil, err
		}
		if fl.NArg() == 0 {
			return words, after, nil
		}
		words, args = append(words, fl.Arg(0)), fl.Args()[1:]
	}
}

func usageErr(err error, usage string) error {
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		return fmt.Errorf("%v\nUsage: %s", err, usage)
	}
	return fmt.Errorf("usage: %s", usage)
}

// oneWord parses a command that takes exactly one word.
func oneWord(fl *flag.FlagSet, args []string, usage string) (string, error) {
	words, after, err := parse(fl, args)
	if err != nil || len(words) != 1 || len(after) != 0 {
		return "", usageErr(err, usage)
	}
	return words[0], nil
}

// isTerminal reports whether questions can be asked; a test seam. /dev/null, the input of a cron job or a
// service, is a character device too, but nobody answers there.
// shortcut: any other character device counts as a terminal; its end of input still means no.
var isTerminal = func() bool {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	null, err := os.Stat(os.DevNull)
	return err == nil && !os.SameFile(fi, null)
}

// confirm asks a yes/no question. Without a terminal it is an error unless yes is set; silence, end of
// input and anything but y or yes mean no.
func confirm(question string, yes bool) error {
	if yes {
		return nil
	}
	if !isTerminal() {
		return errNoTerminal
	}
	fmt.Fprintf(stderr, "%s [y/N] ", question)
	line, _ := bufio.NewReader(stdin).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "y" && a != "yes" {
		return errors.New("not confirmed; nothing was changed")
	}
	return nil
}

var errNoTerminal = errors.New("this command asks first and there is no terminal; add --yes to go on without the question. Nothing was changed")

// cell is sanitize for one table cell or one line: tabs and newlines become visible too.
func cell(s string) string {
	return strings.NewReplacer("\n", `\n`, "\t", `\t`).Replace(sanitize(s))
}

func printTable(w io.Writer, header string, rows [][]string) {
	tw := tabwriter.NewWriter(w, 0, 0, 3, ' ', 0)
	fmt.Fprintln(tw, header)
	for _, r := range rows {
		for i := range r {
			r[i] = cell(r[i])
		}
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	_ = tw.Flush()
}

func printJSON(b []byte) {
	fmt.Fprintln(stdout, strings.TrimRight(sanitizeJSON(string(b)), "\n"))
}

func getInto(path string, v any) ([]byte, error) {
	out, err := adminDo("GET", path, nil)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(out, v); err != nil {
		return nil, errors.New("unexpected reply from the coordinator")
	}
	return out, nil
}

// Jobs

type jobRow struct {
	ID        string          `json:"id"`
	TaskType  string          `json:"task_type"`
	State     domain.JobState `json:"state"`
	CreatedAt time.Time       `json:"created_at"`
}

type jobPage struct {
	Jobs []jobRow `json:"jobs"`
	Next string   `json:"next_cursor"`
}

func listJobs(q url.Values) (page jobPage, raw []byte, err error) {
	raw, err = getInto("/v1/jobs?"+q.Encode(), &page)
	if answered(err, http.StatusMethodNotAllowed) {
		err = errors.New("this coordinator is older than mc and cannot list jobs; use the whole job ID")
	}
	return page, raw, err
}

func printJobs(w io.Writer, jobs []jobRow) {
	var rows [][]string
	for _, j := range jobs {
		rows = append(rows, []string{j.ID, j.TaskType, string(j.State), j.CreatedAt.Local().Format(time.DateTime)})
	}
	printTable(w, "JOB\tTASK\tSTATE\tCREATED", rows)
}

// shortIDPages bounds the search for a short job ID to the caller's newest 5 x 200 jobs.
const shortIDPages = 5

// resolveJob turns "last", the start of an ID's random part, or a whole ID into a whole ID. "last" and
// short IDs come from GET /v1/jobs at that moment, so only the caller's own jobs count (an admin's too),
// and nothing is remembered on this computer that two terminals or coordinators could mix up.
func resolveJob(arg string) (string, error) {
	if strings.Contains(arg, "_") {
		if !validID(arg) {
			return "", fmt.Errorf("%q is not a job ID", arg)
		}
		return arg, nil
	}
	if arg == "last" {
		page, _, err := listJobs(url.Values{"limit": {"1"}})
		if err == nil && len(page.Jobs) == 0 {
			err = errors.New("you have no jobs yet")
		}
		if err != nil {
			return "", err
		}
		return checkedID(page.Jobs[0].ID)
	}
	prefix := strings.ToLower(arg)
	if len(prefix) < 4 || strings.Trim(prefix, "0123456789abcdef") != "" {
		return "", fmt.Errorf(`%q is not a job: give "last", 4 or more characters of the last part of the ID (cc36 for job_4_cc36fcb7c9f5), or the whole ID`, arg)
	}
	var found []jobRow
	q := url.Values{"limit": {"200"}}
	for range shortIDPages {
		page, _, err := listJobs(q)
		if err != nil {
			return "", err
		}
		for _, j := range page.Jobs {
			if strings.HasPrefix(j.ID[strings.LastIndex(j.ID, "_")+1:], prefix) {
				found = append(found, j)
			}
		}
		if page.Next == "" {
			break
		}
		q.Set("after", page.Next)
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("none of your newest %d jobs matches %q; use the whole ID", shortIDPages*200, arg)
	case 1:
		return checkedID(found[0].ID)
	}
	printJobs(stderr, found)
	return "", fmt.Errorf("%d of your jobs match %q; nothing was done, give more characters", len(found), arg)
}

// checkedID keeps an ID from a reply usable as one path segment.
func checkedID(id string) (string, error) {
	if !validID(id) {
		return "", errors.New("unexpected reply from the coordinator")
	}
	return id, nil
}

func cmdList(args []string) error {
	const usage = "mc list [--state failed] [--limit 20] [--after <cursor>] [--all] [--json]"
	fl := flag.NewFlagSet("list", flag.ContinueOnError)
	state := fl.String("state", "", "")
	limit := fl.Int("limit", 20, "")
	after := fl.String("after", "", "")
	all := fl.Bool("all", false, "")
	asJSON := fl.Bool("json", false, "")
	if words, rest, err := parse(fl, args); err != nil || len(words)+len(rest) > 0 {
		return usageErr(err, usage)
	}
	q := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *state != "" {
		q.Set("state", strings.ToUpper(*state))
	}
	if *after != "" {
		q.Set("after", *after)
	}
	if *all {
		q.Set("all", "true")
	}
	page, raw, err := listJobs(q)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(raw)
		return nil
	}
	if len(page.Jobs) == 0 {
		fmt.Fprintln(stdout, "No jobs.")
		return nil
	}
	printJobs(stdout, page.Jobs)
	if page.Next != "" {
		fmt.Fprintf(stderr, "Older jobs: the same command with --after %s\n", cell(page.Next))
	}
	return nil
}

func getJob(id string) (*domain.Job, []byte, error) {
	var job domain.Job
	raw, err := getInto("/v1/jobs/"+id, &job)
	return &job, raw, err
}

func cmdShow(args []string) error {
	fl := flag.NewFlagSet("show", flag.ContinueOnError)
	asJSON := fl.Bool("json", false, "")
	arg, err := oneWord(fl, args, "mc show <job> [--json]")
	if err != nil {
		return err
	}
	id, err := resolveJob(arg)
	if err != nil {
		return err
	}
	job, raw, err := getJob(id)
	if err != nil {
		return err
	}
	if *asJSON {
		printJSON(raw)
		return nil
	}
	coordURL := getCoordinatorURL()
	printJob(coordURL, job, strings.Repeat(" ", 16)) // the column where output and error text start
	attempts, err := fetchAttempts(coordURL, id)
	if err != nil {
		return err
	}
	printAttempts(id, attempts)
	return nil
}

// waitPollInterval is how often `mc wait` reads the job; waitMaxErrors is how many reads in a row may
// find no coordinator (a restart) before it gives up.
var waitPollInterval = time.Second

const waitMaxErrors = 30

func cmdWait(args []string) error {
	arg, err := oneWord(flag.NewFlagSet("wait", flag.ContinueOnError), args, "mc wait <job>")
	if err != nil {
		return err
	}
	id, err := resolveJob(arg)
	if err != nil {
		return err
	}
	for failed := 0; ; time.Sleep(waitPollInterval) {
		job, _, err := getJob(id)
		var he *httpError
		if err != nil {
			failed++
			if errors.As(err, &he) && he.status != http.StatusServiceUnavailable || failed >= waitMaxErrors {
				return err
			}
			continue
		}
		failed = 0
		if !job.State.IsTerminal() {
			continue
		}
		if job.State != domain.StateSucceeded {
			return fmt.Errorf("job %s ended as %s; see mc show %s", id, cell(string(job.State)), id)
		}
		fmt.Fprintf(stdout, "job %s SUCCEEDED\n", id)
		return nil
	}
}

func cmdStop(args []string) error {
	fl := flag.NewFlagSet("stop", flag.ContinueOnError)
	yes := fl.Bool("yes", false, "")
	arg, err := oneWord(fl, args, "mc stop <job> [--yes]")
	if err != nil {
		return err
	}
	id, err := resolveJob(arg)
	if err != nil {
		return err
	}
	job, _, err := getJob(id)
	if err != nil {
		return err
	}
	if job.State.IsTerminal() {
		return fmt.Errorf("job %s already ended as %s; nothing to stop", id, cell(string(job.State)))
	}
	if arg == "last" { // the caller did not name the job; from here on id is the job shown, "last" is not read again
		if err := confirm(fmt.Sprintf("Stop job %s (%s, %s)?", id, cell(job.TaskType), cell(string(job.State))), *yes); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "Stopping job %s (%s, %s)\n", id, cell(job.TaskType), cell(string(job.State)))
	out, err := adminDo("POST", "/v1/jobs/"+id+"/cancel", nil)
	if answered(err, http.StatusConflict) {
		if now, _, nowErr := getJob(id); nowErr == nil && now.State.IsTerminal() {
			return fmt.Errorf("job %s ended as %s in the meantime; nothing was stopped", id, cell(string(now.State)))
		}
	}
	if err != nil {
		return err
	}
	var res struct {
		State domain.JobState `json:"state"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		return errors.New("unexpected reply from the coordinator")
	}
	if res.State == domain.StateCancelled {
		fmt.Fprintln(stdout, "Stopped.")
	} else {
		fmt.Fprintf(stdout, "It is running: the worker stops it at its next check-in, unless it ends first. Now %s.\n", cell(string(res.State)))
	}
	return nil
}

func cmdRun(args []string) error {
	const usage = "mc run echo <text> | sleep <time> | sha256_loop <text> [--times 1000] | container <image@sha256:...> --memory 512MB -- <command>\n       options: --memory 2GB, --timeout 10m"
	tasks := []string{"echo", "sleep", "sha256_loop", "container"}
	fl := flag.NewFlagSet("run", flag.ContinueOnError)
	memory := fl.String("memory", "", "")
	timeout := fl.Duration("timeout", time.Minute, "")
	times := fl.Int("times", 1000, "")
	words, after, err := parse(fl, args)
	if err != nil || len(words) == 0 {
		return usageErr(err, usage)
	}
	task, words := words[0], words[1:]
	if !slices.Contains(tasks, task) {
		return unknown("task", task, tasks)
	}
	for _, a := range args {
		if !utf8.ValidString(a) {
			return errors.New("the command line is not valid UTF-8")
		}
	}
	timesSet := false
	fl.Visit(func(f *flag.Flag) { timesSet = timesSet || f.Name == "times" })
	if timesSet && task != "sha256_loop" {
		return errors.New("--times is only for sha256_loop")
	}
	if *timeout < time.Second || *timeout%time.Second != 0 {
		return errors.New("--timeout must be whole seconds, such as 90s or 10m")
	}
	req := map[string]any{"task_type": task, "timeout_seconds": int64(*timeout / time.Second)}
	if *memory != "" {
		mb, err := parseMemory(*memory)
		if err != nil {
			return err
		}
		req["requirements"] = map[string]any{"memory_mb": mb}
	}
	text := strings.Join(append(slices.Clone(words), after...), " ")
	switch task {
	case "echo":
		if text == "" {
			return usageErr(nil, usage)
		}
		req["payload"] = text
	case "sleep":
		d, err := time.ParseDuration(text)
		if err != nil || d < 0 || d%time.Millisecond != 0 {
			return fmt.Errorf("sleep needs one time such as 5s or 500ms, not %q", text)
		}
		req["payload"] = map[string]any{"duration_ms": d.Milliseconds()}
	case "sha256_loop":
		if text == "" {
			return usageErr(nil, usage)
		}
		req["payload"] = map[string]any{"iterations": *times, "input": text}
	case "container":
		// The image, its digest, the allowlist, the scope and the limits are checked by the coordinator and
		// the worker (V3-1, V3-2g). mc fills in nothing the caller left out: no default image or memory.
		if len(words) != 1 || len(after) == 0 {
			return errors.New("a container needs one image and, after --, its command: mc run container <image@sha256:...> --memory 512MB -- go test ./...")
		}
		if *memory == "" {
			return errors.New("a container needs a memory limit: add --memory 512MB before the --")
		}
		req["payload"] = map[string]any{"image": words[0], "command": after}
	}
	out, err := adminDo("POST", "/v1/jobs", req)
	if err != nil {
		return err
	}
	var job jobRow
	if err := json.Unmarshal(out, &job); err != nil {
		return errors.New("unexpected reply from the coordinator")
	}
	fmt.Fprintf(stdout, "Started job %s (%s)\n", cell(job.ID), cell(job.TaskType))
	fmt.Fprintf(stderr, "See it: mc show %s\n", cell(job.ID[strings.LastIndex(job.ID, "_")+1:]))
	return nil
}

// parseMemory reads 512MB or 2GB as MiB, the unit of requirements.memory_mb (1GB is 1024).
func parseMemory(s string) (int64, error) {
	up, factor := strings.ToUpper(s), int64(1)
	num, ok := strings.CutSuffix(up, "MB")
	if !ok {
		num, ok = strings.CutSuffix(up, "GB")
		factor = 1024
	}
	n, err := strconv.ParseInt(num, 10, 64)
	if !ok || err != nil || n < 1 || n > math.MaxInt32/factor {
		return 0, fmt.Errorf("--memory must be a whole number with MB or GB, such as 512MB or 2GB, not %q", s)
	}
	return n * factor, nil
}

// Status

func cmdStatus(args []string) error {
	fl := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fl.Bool("json", false, "")
	if words, after, err := parse(fl, args); err != nil || len(words)+len(after) > 0 {
		return usageErr(err, "mc status [--json]")
	}
	st := struct {
		Coordinator    string `json:"coordinator"`
		Ready          string `json:"ready"`
		Jobs           string `json:"jobs"`
		Workers        string `json:"workers"`
		WorkersHealthy *int   `json:"workers_healthy"`
		WorkersTotal   *int   `json:"workers_total"`
		OK             bool   `json:"ok"`
	}{Ready: "yes", OK: true}
	for _, s := range strings.Split(getCoordinatorURL(), ",") {
		shown := "(unreadable address)" // never echo a password typed into the URL
		if u, err := url.Parse(strings.TrimSpace(s)); err == nil {
			shown = u.Redacted()
		}
		st.Coordinator = strings.TrimSpace(st.Coordinator + " " + shown)
	}
	bad := func(err error) string { st.OK = false; return "PROBLEM: " + err.Error() }
	if _, err := adminDo("GET", "/readyz", nil); err != nil {
		st.Ready = bad(err)
	}
	switch page, _, err := listJobs(url.Values{"limit": {"1"}}); {
	case answered(err, http.StatusForbidden):
		st.Jobs = "this token may not read jobs"
	case err != nil:
		st.Jobs = bad(err)
	case len(page.Jobs) == 0:
		st.Jobs = "none yet"
	default:
		st.Jobs = fmt.Sprintf("newest: %s (%s, %s)", page.Jobs[0].ID, page.Jobs[0].TaskType, page.Jobs[0].State)
	}
	switch ws, _, err := listWorkers(); {
	case answered(err, http.StatusForbidden):
		st.Workers = "not visible with this token (needs cluster:read)"
	case err != nil:
		st.Workers = bad(err)
	default:
		healthy, total := 0, len(ws)
		for _, w := range ws {
			if w.Status == string(domain.WorkerStatusHealthy) {
				healthy++
			}
		}
		st.WorkersHealthy, st.WorkersTotal = &healthy, &total
		st.Workers = fmt.Sprintf("%d of %d healthy", healthy, total)
		if healthy == 0 {
			st.Workers = bad(errors.New(st.Workers + "; jobs will wait"))
		}
	}
	if *asJSON {
		b, _ := json.Marshal(st)
		printJSON(b)
	} else {
		fmt.Fprintf(stdout, "Coordinator  %s\nReady        %s\nYour jobs    %s\nWorkers      %s\n",
			cell(st.Coordinator), cell(st.Ready), cell(st.Jobs), cell(st.Workers))
	}
	if !st.OK {
		return errors.New("not everything is well")
	}
	return nil
}

// Machines

type workerRow struct {
	ID              string    `json:"id"`
	Status          string    `json:"status"`
	TotalSlots      int       `json:"total_slots"`
	AvailableSlots  int       `json:"available_slots"`
	LastHeartbeatAt time.Time `json:"last_heartbeat_at"`
	NodeID          string    `json:"node_id"`
}

func listWorkers() ([]workerRow, []byte, error) {
	var res struct {
		Workers []workerRow `json:"workers"`
	}
	raw, err := getInto("/v1/workers", &res)
	return res.Workers, raw, err
}

func cmdMachines(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return machinesList(args)
	}
	sub, rest := args[0], args[1:]
	fl := flag.NewFlagSet("machines "+sub, flag.ContinueOnError)
	switch sub {
	case "add":
		if err := adminEnrollTokenCreate(rest); err != nil {
			return err
		}
		fmt.Fprintln(stderr, "On the new machine: worker enroll --token-file <file>. Then here: mc machines approve <machine>")
		return nil
	case "approve":
		yes := fl.Bool("yes", false, "")
		fp := fl.String("fingerprint", "", "")
		arg, err := oneWord(fl, rest, "mc machines approve <machine> [--fingerprint sha256:... [--yes]]")
		if err != nil {
			return err
		}
		node, err := resolveNode(arg, nil)
		if err != nil {
			return err
		}
		if !*yes && !isTerminal() {
			return errNoTerminal
		}
		return adminNodeApprove([]string{node.NodeID, "--fingerprint=" + *fp, "--yes=" + strconv.FormatBool(*yes)})
	case "pause":
		wait := fl.Bool("wait", false, "")
		timeout := fl.Duration("timeout", 10*time.Minute, "")
		arg, err := oneWord(fl, rest, "mc machines pause <machine> [--wait [--timeout 10m]]")
		if err != nil {
			return err
		}
		id, err := resolveWorker(arg)
		if err != nil {
			return err
		}
		return adminWorkerDrain([]string{id, "--wait=" + strconv.FormatBool(*wait), "--timeout=" + timeout.String()})
	case "resume":
		arg, err := oneWord(fl, rest, "mc machines resume <machine>")
		if err != nil {
			return err
		}
		id, err := resolveWorker(arg)
		if err != nil {
			return err
		}
		return adminPost([]string{id}, "/v1/admin/workers/%s/undrain", "worker undrained")
	case "remove":
		yes := fl.Bool("yes", false, "")
		arg, err := oneWord(fl, rest, "mc machines remove <machine> [--yes]")
		if err != nil {
			return err
		}
		workers, _, err := listWorkers()
		if err != nil {
			return err
		}
		node, err := resolveNode(arg, func(n nodeView) bool {
			return arg != "" && n.DisplayName == arg || slices.ContainsFunc(workers, func(w workerRow) bool { return w.ID == arg && w.NodeID == n.NodeID })
		})
		if err != nil {
			return err
		}
		if err := confirm(fmt.Sprintf("Remove machine %s (%s, %s)? Its certificate stops working at once; to come back it must be added and approved again.",
			node.NodeID, cell(node.DisplayName), cell(node.State)), *yes); err != nil {
			return err
		}
		return adminPost([]string{node.NodeID}, "/v1/admin/nodes/%s/revoke", "node revoked")
	}
	return unknown("command", "machines "+sub, []string{"machines add", "machines approve", "machines pause", "machines resume", "machines remove"})
}

func machinesList(args []string) error {
	fl := flag.NewFlagSet("machines", flag.ContinueOnError)
	asJSON := fl.Bool("json", false, "")
	if words, after, err := parse(fl, args); err != nil || len(words)+len(after) > 0 {
		return usageErr(err, "mc machines [--json]")
	}
	workers, raw, err := listWorkers()
	if err != nil {
		return err
	}
	nodes, err := listNodes()
	if err != nil && !answered(err, http.StatusForbidden, http.StatusNotFound) { // not an admin, or auth off
		return err
	}
	if *asJSON {
		var res map[string]any
		_ = json.Unmarshal(raw, &res) // listWorkers decoded it already
		res["nodes"] = nodes
		b, _ := json.Marshal(res)
		printJSON(b)
		return nil
	}
	var rows [][]string
	add := func(machine, name, state string, w workerRow) {
		rows = append(rows, []string{machine, name, state, w.ID, w.Status, fmt.Sprintf("%d/%d", w.AvailableSlots, w.TotalSlots),
			w.LastHeartbeatAt.Local().Format(time.DateTime)})
	}
	shown := map[string]bool{}
	for _, n := range nodes {
		shown[n.NodeID] = true
		found := false
		for _, w := range workers {
			if w.NodeID == n.NodeID {
				add(n.NodeID, n.DisplayName, n.State, w)
				found = true
			}
		}
		if !found {
			rows = append(rows, []string{n.NodeID, n.DisplayName, n.State, "-", "-", "-", "-"})
		}
	}
	for _, w := range workers {
		if !shown[w.NodeID] || w.NodeID == "" {
			add(fmt.Sprint(orDash(nilIfEmpty(w.NodeID))), "-", "-", w)
		}
	}
	if len(rows) == 0 {
		fmt.Fprintln(stdout, "No machines.")
		return nil
	}
	printTable(stdout, "MACHINE\tNAME\tACCESS\tWORKER\tSTATUS\tFREE\tLAST SEEN", rows)
	return nil
}

func nilIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// resolveNode finds one machine by its ID or the start of it. Node IDs are random UUIDs, so their first
// characters differ, unlike those of job IDs. also, if not nil, accepts more machines; a whole machine ID
// wins over it, because a machine chooses its own name.
func resolveNode(arg string, also func(nodeView) bool) (*nodeView, error) {
	nodes, err := listNodes()
	if err != nil {
		return nil, err
	}
	var found []nodeView
	for _, n := range nodes {
		if n.NodeID == arg {
			found = []nodeView{n}
			break
		}
		if len(arg) >= 4 && strings.HasPrefix(n.NodeID, strings.ToLower(arg)) || also != nil && also(n) {
			found = append(found, n)
		}
	}
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("no machine matches %q; see mc machines", arg)
	case 1:
		_, err := checkedID(found[0].NodeID)
		return &found[0], err
	}
	var rows [][]string
	for _, n := range found {
		rows = append(rows, []string{n.NodeID, n.DisplayName, n.State})
	}
	printTable(stderr, "MACHINE\tNAME\tACCESS", rows)
	return nil, fmt.Errorf("%d machines match %q; nothing was done, give more of the machine ID", len(found), arg)
}

// resolveWorker finds the worker to pause or resume: a whole worker ID, or a machine that runs one worker.
// A worker ID is worker_<host>_<pid> or a name the owner chose, so it has no random part to shorten.
func resolveWorker(arg string) (string, error) {
	workers, _, err := listWorkers()
	if err != nil {
		return "", err
	}
	var found []workerRow
	for _, w := range workers {
		if w.ID == arg {
			return checkedID(w.ID)
		}
		if len(arg) >= 4 && strings.HasPrefix(w.NodeID, strings.ToLower(arg)) {
			found = append(found, w)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no worker or machine matches %q; see mc machines", arg)
	case 1:
		return checkedID(found[0].ID)
	}
	var rows [][]string
	for _, w := range found {
		rows = append(rows, []string{w.NodeID, w.ID, w.Status})
	}
	printTable(stderr, "MACHINE\tWORKER\tSTATUS", rows)
	return "", fmt.Errorf("%d workers match %q; nothing was done, give the whole worker ID", len(found), arg)
}

// People

func cmdPeople(args []string) error {
	const usage = "mc people add <name> | mc people remove <name> [--yes [--last-admin]]"
	if len(args) == 0 {
		return usageErr(nil, usage)
	}
	fl := flag.NewFlagSet("people "+args[0], flag.ContinueOnError)
	switch args[0] {
	case "add":
		name, err := oneWord(fl, args[1:], usage)
		if err != nil {
			return err
		}
		if _, err := adminDo("POST", "/v1/admin/clients", map[string]any{"name": name}); err != nil {
			return err
		}
		if err := adminTokenCreate([]string{"--client", name}); err != nil {
			return fmt.Errorf("%s was added but has no token yet: %w\nTry again: mc admin token create --client %s", name, err, name)
		}
		return nil
	case "remove":
		yes := fl.Bool("yes", false, "")
		lastAdmin := fl.Bool("last-admin", false, "")
		name, err := oneWord(fl, args[1:], usage)
		if err != nil {
			return err
		}
		return peopleRemove(name, *yes, *lastAdmin)
	}
	return unknown("command", "people "+args[0], []string{"people add", "people remove"})
}

func peopleRemove(name string, yes, lastAdmin bool) error {
	type person struct {
		ID         string   `json:"id"`
		Name       string   `json:"name"`
		Scopes     []string `json:"scopes"`
		DisabledAt *string  `json:"disabled_at"`
	}
	var res struct {
		Clients []person `json:"clients"`
	}
	if _, err := getInto("/v1/admin/clients", &res); err != nil {
		return err
	}
	var found []person
	var rows [][]string
	for _, c := range res.Clients {
		if c.DisabledAt == nil && (c.Name == name || c.ID == name) {
			found = append(found, c)
			rows = append(rows, []string{c.ID, c.Name, strings.Join(c.Scopes, ",")})
		}
	}
	switch len(found) {
	case 0:
		return fmt.Errorf("nobody named %q has access", name)
	case 1:
	default:
		printTable(stderr, "ID\tNAME\tMAY", rows)
		return fmt.Errorf("%d people match %q; nothing was done, give the ID instead of the name", len(found), name)
	}
	p := found[0]
	isAdmin := func(c person) bool { return c.DisabledAt == nil && slices.Contains(c.Scopes, "admin") }
	warning := ""
	if isAdmin(p) && !slices.ContainsFunc(res.Clients, func(c person) bool { return c.ID != p.ID && isAdmin(c) }) {
		warning = fmt.Sprintf("%s is the ONLY administrator. Afterwards nobody can manage people or machines; the only way back is Part C of docs/runbooks/restore.md, on the database itself.\n", cell(p.Name))
		if yes && !lastAdmin {
			return errors.New(warning + "Nothing was changed; --yes needs --last-admin too")
		}
	}
	if err := confirm(warning+fmt.Sprintf("Take away the access of %s (%s, may: %s)? Every token of this person stops working at once.",
		cell(p.Name), cell(p.ID), cell(strings.Join(p.Scopes, ","))), yes); err != nil {
		return err
	}
	return adminPost([]string{p.ID}, "/v1/admin/clients/%s/disable", "client disabled")
}
