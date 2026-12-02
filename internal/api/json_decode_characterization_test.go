package api_test

// C3-PROBE: characterization of request JSON decoding on the seven decode paths, the "before"
// baseline for OD-27 (SEC-038, SEC-039). Every row pins today's behaviour and does not judge it.
// Rows whose name starts with OD27_ are the ones OD-27 decides to change (reject trailing JSON
// values and duplicate keys). C3 flipped exactly those plus, per the owner's 2026-12-02 answers,
// duplicate_key_case_variant and oversized_trailing_whitespace on every path (36 rows, all now
// 400 MALFORMED_JSON); every other row still pins the pre-C3 behaviour.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
)

// kv is one top-level member, kept in order so duplicate and case rows control which value is last.
type kv struct{ k, v string }

func objOf(fs []kv) string {
	parts := make([]string, len(fs))
	for i, f := range fs {
		parts[i] = fmt.Sprintf("%q:%s", f.k, f.v)
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// withVal replaces key k's value, or appends k when absent.
func withVal(fs []kv, k, v string) []kv {
	out := append([]kv(nil), fs...)
	for i := range out {
		if out[i].k == k {
			out[i].v = v
			return out
		}
	}
	return append(out, kv{k, v})
}

func renameKey(fs []kv, from, to string) []kv {
	out := append([]kv(nil), fs...)
	for i := range out {
		if out[i].k == from {
			out[i].k = to
		}
	}
	return out
}

func valOf(fs []kv, k string) string {
	for _, f := range fs {
		if f.k == k {
			return f.v
		}
	}
	return ""
}

// pick renders the listed dotted paths of a JSON object; strings are quoted so a U+FFFD shows.
func pick(t *testing.T, body string, paths ...string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return "unreadable:" + body
	}
	var out []string
	for _, p := range paths {
		var cur any = m
		for _, seg := range strings.Split(p, ".") {
			if mm, ok := cur.(map[string]any); ok {
				cur = mm[seg]
			} else {
				cur = nil
			}
		}
		if s, ok := cur.(string); ok {
			out = append(out, fmt.Sprintf("%s=%q", p, s))
		} else if b, err := json.Marshal(cur); err == nil {
			out = append(out, fmt.Sprintf("%s=%s", p, b))
		}
	}
	return strings.Join(out, " ")
}

// decodePath is one of the seven decode sites (handlers.go 203, 376 (+402), 443, 504, 570;
// nodes.go 29, 59).
type decodePath struct {
	name string
	// setup prepares state and returns the route URL, the valid base body and the job ID, if any.
	setup func(t *testing.T, e *nodeEnv) (string, []kv, string)
	// observe reads what the request stored, through the read API.
	observe func(t *testing.T, e *nodeEnv, respBody, jobID string) string

	dupKey, dupFirst string // duplicate rows put dupKey=dupFirst before the base value
	caseFrom, caseTo string // case row renames caseFrom to caseTo
	utf8Key, utf8Raw string // invalid UTF-8 row sets utf8Key to utf8Raw (raw bytes)
	nullKey          string // a field the handler requires
	numKey           string // a numeric field; "" skips the number-as-string row
	extra            func(base []kv) []row
}

type row struct{ name, body string }

const badUTF8 = "\"bad\xffbyte\""

func nest(n int) string { return strings.Repeat("[", n) + strings.Repeat("]", n) }

func matrixRows(p decodePath, base []kv) []row {
	b := objOf(base)
	pre := append([]kv{{p.dupKey, p.dupFirst}}, base...)
	preCase := append([]kv{{strings.ToUpper(p.dupKey), p.dupFirst}}, base...)
	rows := []row{
		{"baseline", b},
		{"OD27_trailing_second_value", b + b},
		{"OD27_trailing_garbage", b + "x"},
		{"trailing_whitespace", b + " \n\t "},
		{"OD27_duplicate_key", objOf(pre)},
		// Whether a case-variant repeat counts as a duplicate is an open OD-27 question (report).
		{"duplicate_key_case_variant", objOf(preCase)},
		{"unknown_field", objOf(withVal(base, "zz_unknown", `{"a":[1,2]}`))},
		{"case_different_key", objOf(renameKey(base, p.caseFrom, p.caseTo))},
		{"invalid_utf8_in_string", objOf(withVal(base, p.utf8Key, p.utf8Raw))},
		{"null_required_field", objOf(withVal(base, p.nullKey, "null"))},
		{"empty_body", ""},
		// The 1 MiB request limit: api.MaxRequestSizeBytes (server.go), via http.MaxBytesReader.
		{"oversized_body", objOf(withVal(base, "zz_pad", `"`+strings.Repeat("a", api.MaxRequestSizeBytes)+`"`))},
		{"oversized_trailing_whitespace", b + strings.Repeat(" ", api.MaxRequestSizeBytes)},
		// jsontext maxNestingDepth is 10000 (encoding/json/jsontext/state.go:53 in go1.27.4).
		{"deep_nesting_10000", objOf(withVal(base, "zz_deep", nest(9999)))},
		{"deep_nesting_10001", objOf(withVal(base, "zz_deep", nest(10000)))},
	}
	if p.numKey != "" {
		rows = append(rows, row{"number_as_string", objOf(withVal(base, p.numKey, `"`+valOf(base, p.numKey)+`"`))})
	}
	if p.extra != nil {
		rows = append(rows, p.extra(base)...)
	}
	return rows
}

// assign registers worker-1, submits an echo job and polls it, so result and renew have a live
// attempt and lease.
func assign(t *testing.T, e *nodeEnv) coordinator.WorkAssignment {
	t.Helper()
	if st, _, b := e.post(t, "/v1/workers/register", `{"id":"worker-1","version":"v","total_slots":2,"supported_tasks":["echo"]}`); st != 200 {
		t.Fatalf("register worker: %d %s", st, b)
	}
	if st, _, b := e.post(t, "/v1/jobs", `{"task_type":"echo","payload":{"message":"hi"}}`); st != 201 {
		t.Fatalf("submit: %d %s", st, b)
	}
	st, _, b := e.post(t, "/v1/workers/worker-1/poll", "")
	if st != 200 {
		t.Fatalf("poll: %d %s", st, b)
	}
	var res struct {
		Assignment coordinator.WorkAssignment `json:"assignment"`
	}
	if err := json.Unmarshal([]byte(b), &res); err != nil {
		t.Fatal(err)
	}
	return res.Assignment
}

func workerObs(t *testing.T, e *nodeEnv, keys ...string) string {
	t.Helper()
	_, _, b := e.get(t, "/v1/workers")
	var l struct {
		Workers []json.RawMessage `json:"workers"`
	}
	if err := json.Unmarshal([]byte(b), &l); err != nil || len(l.Workers) == 0 {
		return "no worker"
	}
	return pick(t, string(l.Workers[0]), keys...)
}

var decodePaths = []decodePath{
	{
		name: "HandleSubmitJob_POST_v1_jobs",
		setup: func(t *testing.T, e *nodeEnv) (string, []kv, string) {
			return "/v1/jobs", []kv{{"task_type", `"echo"`}, {"payload", `{"message":"hi"}`}, {"timeout_seconds", "30"}}, ""
		},
		observe: func(t *testing.T, e *nodeEnv, resp, _ string) string {
			var j struct{ ID string }
			if json.Unmarshal([]byte(resp), &j) != nil || j.ID == "" {
				return "no job"
			}
			_, _, b := e.get(t, "/v1/jobs/"+j.ID)
			// payload is the raw bytes read back, so a row can pin byte-exact storage (fix round 1).
			var g struct{ Payload json.RawMessage }
			if err := json.Unmarshal([]byte(b), &g); err != nil {
				return "unreadable:" + b
			}
			return pick(t, b, "task_type") + " payload=" + string(g.Payload) + " " + pick(t, b, "timeout_seconds", "max_attempts")
		},
		dupKey: "timeout_seconds", dupFirst: "45",
		caseFrom: "task_type", caseTo: "Task_Type",
		utf8Key: "payload", utf8Raw: `{"message":` + badUTF8 + `}`,
		nullKey: "task_type", numKey: "timeout_seconds",
		// payload is json.RawMessage: duplicates are rejected at every depth, but case-insensitive
		// matching does not apply inside it, so {"a":1,"A":2} is two keys (C3 fix round 1).
		extra: func(base []kv) []row {
			return []row{
				{"OD27_nested_duplicate_payload", objOf(withVal(base, "payload", `{"a":1,"a":2}`))},
				{"nested_case_variant_payload_kept", objOf(withVal(base, "payload", `{"a":1,"A":2}`))},
				{"nested_duplicate_deep", objOf(withVal(base, "payload", `{"x":{"y":{"a":1,"a":2}}}`))},
				// C3b: invalid UTF-8 is rejected anywhere in a submit body; valid non-ASCII is kept byte for byte.
				{"C3b_invalid_utf8_in_task_type", objOf(withVal(base, "task_type", badUTF8))},
				{"C3b_invalid_utf8_in_unknown_field", objOf(withVal(base, "zz_note", badUTF8))},
				{"C3b_invalid_utf8_in_payload_member_name", objOf(withVal(base, "payload", `{`+badUTF8+`:1}`))},
				{"valid_non_ascii_payload_kept", objOf(withVal(base, "payload", `{"m":["é","日本"]}`))},
			}
		},
	},
	{
		name: "HandleRegisterWorker_POST_v1_workers_register",
		setup: func(t *testing.T, e *nodeEnv) (string, []kv, string) {
			e.mustRegisterNode(t, nid(1), 1024)
			return "/v1/workers/register", []kv{{"id", `"worker-1"`}, {"version", `"v1"`}, {"total_slots", "2"}, {"supported_tasks", `["echo"]`}, {"node_id", fmt.Sprintf("%q", nid(1))}}, ""
		},
		observe: func(t *testing.T, e *nodeEnv, _, jobID string) string {
			return workerObs(t, e, "id", "version", "total_slots", "node_id")
		},
		dupKey: "version", dupFirst: `"v-first"`,
		caseFrom: "id", caseTo: "ID",
		utf8Key: "version", utf8Raw: badUTF8,
		nullKey: "id", numKey: "total_slots",
		// The inner json.Unmarshal of node_id (handlers.go:402) is part of this path.
		extra: func(base []kv) []row {
			pre := append([]kv{{"node_id", `"not-a-node"`}}, base...)
			return []row{
				{"inner_node_id_invalid_utf8", objOf(withVal(base, "node_id", badUTF8))},
				{"inner_node_id_number_as_string_type", objOf(withVal(base, "node_id", "7"))},
				{"OD27_inner_node_id_duplicate_key", objOf(pre)},
			}
		},
	},
	{
		name: "HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat",
		setup: func(t *testing.T, e *nodeEnv) (string, []kv, string) {
			if st, _, b := e.post(t, "/v1/workers/register", `{"id":"worker-1","version":"v","total_slots":2,"supported_tasks":["echo"]}`); st != 200 {
				t.Fatalf("register worker: %d %s", st, b)
			}
			e.clk.Advance(time.Second) // so a stored heartbeat moves last_heartbeat_at
			return "/v1/workers/worker-1/heartbeat", []kv{{"available_slots", "1"}}, ""
		},
		observe: func(t *testing.T, e *nodeEnv, _, jobID string) string {
			// The repository ignores available_slots (storage/inmemory.go RecordHeartbeat), so which
			// duplicate wins is not observable on this path; last_heartbeat_at shows the call stored.
			return workerObs(t, e, "last_heartbeat_at")
		},
		dupKey: "available_slots", dupFirst: "0",
		caseFrom: "available_slots", caseTo: "Available_Slots",
		// HeartbeatRequest has no string field, so the bad bytes sit in an unknown member.
		utf8Key: "zz_note", utf8Raw: badUTF8,
		nullKey: "available_slots", numKey: "available_slots",
	},
	{
		name: "HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result",
		setup: func(t *testing.T, e *nodeEnv) (string, []kv, string) {
			a := assign(t, e)
			return "/v1/jobs/" + a.JobID + "/attempts/" + a.AttemptID + "/result",
				[]kv{{"lease_token", fmt.Sprintf("%q", a.LeaseToken)}, {"worker_id", `"worker-1"`}, {"exit_code", "0"}, {"output", `"ok"`}}, a.JobID
		},
		observe: func(t *testing.T, e *nodeEnv, _, jobID string) string {
			_, _, b := e.get(t, "/v1/jobs/"+jobID+"/attempts")
			var l struct {
				Attempts []json.RawMessage `json:"attempts"`
			}
			if json.Unmarshal([]byte(b), &l) != nil || len(l.Attempts) == 0 {
				return "no attempt"
			}
			return pick(t, string(l.Attempts[0]), "state", "exit_code", "output")
		},
		dupKey: "output", dupFirst: `"first"`,
		caseFrom: "output", caseTo: "Output",
		utf8Key: "output", utf8Raw: badUTF8,
		nullKey: "worker_id", numKey: "exit_code",
	},
	{
		name: "HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew",
		setup: func(t *testing.T, e *nodeEnv) (string, []kv, string) {
			a := assign(t, e)
			e.clk.Advance(time.Second) // so a stored renewal moves lease_expires_at
			return "/v1/jobs/" + a.JobID + "/attempts/" + a.AttemptID + "/renew",
				[]kv{{"lease_token", fmt.Sprintf("%q", a.LeaseToken)}, {"worker_id", `"worker-1"`}}, a.JobID
		},
		observe: func(t *testing.T, e *nodeEnv, _, jobID string) string {
			_, _, b := e.get(t, "/v1/jobs/"+jobID+"/attempts")
			var l struct {
				Attempts []json.RawMessage `json:"attempts"`
			}
			if json.Unmarshal([]byte(b), &l) != nil || len(l.Attempts) == 0 {
				return "no attempt"
			}
			return pick(t, string(l.Attempts[0]), "state", "lease_expires_at")
		},
		dupKey: "worker_id", dupFirst: `"bogus-worker"`,
		caseFrom: "worker_id", caseTo: "Worker_Id",
		utf8Key: "lease_token", utf8Raw: badUTF8,
		nullKey: "worker_id",
		numKey:  "", // RenewLeaseRequest has no numeric field: number_as_string cannot apply
	},
	{
		name: "HandleRegisterNode_POST_v1_nodes_register",
		setup: func(t *testing.T, e *nodeEnv) (string, []kv, string) {
			return "/v1/nodes/register", []kv{
				{"node_id", fmt.Sprintf("%q", nid(1))}, {"display_name", `"desk"`}, {"contract_version", "1"}, {"agent_version", `"a1"`},
				{"hardware", `{"os":"linux","arch":"amd64","cpu_model":null,"cpu_logical_cores":8,"cpu_physical_cores":4,"memory_total_bytes":1024,"disk_total_bytes":null,"gpu_count":null,"gpu_model":null,"gpu_vram_total_bytes":null}`},
			}, ""
		},
		observe: func(t *testing.T, e *nodeEnv, _, jobID string) string {
			st, _, b := e.get(t, "/v1/nodes/"+nid(1))
			if st != 200 {
				return "no node"
			}
			return pick(t, b, "display_name", "hardware.os", "hardware.memory_total_bytes")
		},
		dupKey: "display_name", dupFirst: `"first"`,
		caseFrom: "display_name", caseTo: "Display_Name",
		utf8Key: "display_name", utf8Raw: badUTF8,
		nullKey: "node_id", numKey: "contract_version",
		// hardware is a struct, so v1 case-insensitive matching makes "OS" a duplicate of "os".
		extra: func(base []kv) []row {
			hw := strings.Replace(valOf(base, "hardware"), `"os":"linux",`, `"os":"linux","OS":"darwin",`, 1)
			return []row{{"nested_hardware_case_variant_duplicate", objOf(withVal(base, "hardware", hw))}}
		},
	},
	{
		name: "HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry",
		setup: func(t *testing.T, e *nodeEnv) (string, []kv, string) {
			e.mustRegisterNode(t, nid(1), 1024)
			return "/v1/nodes/" + nid(1) + "/telemetry", []kv{
				{"contract_version", "1"}, {"session_id", fmt.Sprintf("%q", nid(100))}, {"seq", "1"}, {"sample_age_ms", "0"},
				{"cpu_load_1m_milli", "851"}, {"memory_available_bytes", "512"}, {"disk_free_bytes", "null"},
			}, ""
		},
		observe: func(t *testing.T, e *nodeEnv, _, jobID string) string {
			_, _, b := e.get(t, "/v1/nodes/"+nid(1))
			return pick(t, b, "telemetry.cpu_load_1m_milli", "telemetry.memory_available_bytes")
		},
		dupKey: "cpu_load_1m_milli", dupFirst: "111",
		caseFrom: "cpu_load_1m_milli", caseTo: "Cpu_Load_1m_Milli",
		utf8Key: "session_id", utf8Raw: badUTF8,
		nullKey: "contract_version", numKey: "seq",
	},
}

func TestAPI_JSONDecodeCharacterization(t *testing.T) {
	for _, p := range decodePaths {
		_, probeBase, _ := p.setup(t, newNodeEnv(t, true))
		for i, r := range matrixRows(p, probeBase) {
			t.Run(p.name+"/"+r.name, func(t *testing.T) {
				e := newNodeEnv(t, true)
				url, base, jobID := p.setup(t, e)
				// Lease tokens are fresh per environment: rebuild the same row from this setup.
				body := matrixRows(p, base)[i].body
				st, _, resp := e.post(t, url, body)
				code := ""
				if st >= 400 {
					code = codeOf(t, resp)
				}
				got := fmt.Sprintf("%d %s | %s", st, code, p.observe(t, e, resp, jobID))
				if want, ok := characterizationWant[p.name+"/"+r.name]; !ok || got != want {
					t.Errorf("%s/%s\n got: %q\nwant: %q", p.name, r.name, got, want)
				}
			})
		}
	}
}

// characterizationWant is today's result per path/row: "status CODE | stored observation".
var characterizationWant = map[string]string{
	"HandleSubmitJob_POST_v1_jobs/baseline":                   "201  | task_type=\"echo\" payload={\"message\":\"hi\"} timeout_seconds=30 max_attempts=3",
	"HandleSubmitJob_POST_v1_jobs/OD27_trailing_second_value": "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/OD27_trailing_garbage":      "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/trailing_whitespace":        "201  | task_type=\"echo\" payload={\"message\":\"hi\"} timeout_seconds=30 max_attempts=3",
	"HandleSubmitJob_POST_v1_jobs/OD27_duplicate_key":         "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/duplicate_key_case_variant": "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/unknown_field":              "201  | task_type=\"echo\" payload={\"message\":\"hi\"} timeout_seconds=30 max_attempts=3",
	"HandleSubmitJob_POST_v1_jobs/case_different_key":         "201  | task_type=\"echo\" payload={\"message\":\"hi\"} timeout_seconds=30 max_attempts=3",
	// C3b (owner decision 2026-12-03): was 201 with the byte stored and echoed raw; submit now rejects it.
	"HandleSubmitJob_POST_v1_jobs/invalid_utf8_in_string":                                         "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_task_type":                                  "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_unknown_field":                              "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/C3b_invalid_utf8_in_payload_member_name":                        "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/valid_non_ascii_payload_kept":                                   "201  | task_type=\"echo\" payload={\"m\":[\"é\",\"日本\"]} timeout_seconds=30 max_attempts=3",
	"HandleSubmitJob_POST_v1_jobs/OD27_nested_duplicate_payload":                                  "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/nested_case_variant_payload_kept":                               "201  | task_type=\"echo\" payload={\"a\":1,\"A\":2} timeout_seconds=30 max_attempts=3",
	"HandleSubmitJob_POST_v1_jobs/nested_duplicate_deep":                                          "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/null_required_field":                                            "400 INVALID_REQUEST | no job",
	"HandleSubmitJob_POST_v1_jobs/empty_body":                                                     "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/oversized_body":                                                 "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/oversized_trailing_whitespace":                                  "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/deep_nesting_10000":                                             "201  | task_type=\"echo\" payload={\"message\":\"hi\"} timeout_seconds=30 max_attempts=3",
	"HandleSubmitJob_POST_v1_jobs/deep_nesting_10001":                                             "400 MALFORMED_JSON | no job",
	"HandleSubmitJob_POST_v1_jobs/number_as_string":                                               "400 MALFORMED_JSON | no job",
	"HandleRegisterWorker_POST_v1_workers_register/baseline":                                      "200  | id=\"worker-1\" version=\"v1\" total_slots=2 node_id=\"abc00001-0000-4000-8000-000000000001\"",
	"HandleRegisterWorker_POST_v1_workers_register/OD27_trailing_second_value":                    "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/OD27_trailing_garbage":                         "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/trailing_whitespace":                           "200  | id=\"worker-1\" version=\"v1\" total_slots=2 node_id=\"abc00001-0000-4000-8000-000000000001\"",
	"HandleRegisterWorker_POST_v1_workers_register/OD27_duplicate_key":                            "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/duplicate_key_case_variant":                    "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/unknown_field":                                 "200  | id=\"worker-1\" version=\"v1\" total_slots=2 node_id=\"abc00001-0000-4000-8000-000000000001\"",
	"HandleRegisterWorker_POST_v1_workers_register/case_different_key":                            "200  | id=\"worker-1\" version=\"v1\" total_slots=2 node_id=\"abc00001-0000-4000-8000-000000000001\"",
	"HandleRegisterWorker_POST_v1_workers_register/invalid_utf8_in_string":                        "200  | id=\"worker-1\" version=\"bad�byte\" total_slots=2 node_id=\"abc00001-0000-4000-8000-000000000001\"",
	"HandleRegisterWorker_POST_v1_workers_register/null_required_field":                           "400 INVALID_REQUEST | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/empty_body":                                    "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/oversized_body":                                "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/oversized_trailing_whitespace":                 "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/deep_nesting_10000":                            "200  | id=\"worker-1\" version=\"v1\" total_slots=2 node_id=\"abc00001-0000-4000-8000-000000000001\"",
	"HandleRegisterWorker_POST_v1_workers_register/deep_nesting_10001":                            "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/number_as_string":                              "400 MALFORMED_JSON | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/inner_node_id_invalid_utf8":                    "400 INVALID_REQUEST | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/inner_node_id_number_as_string_type":           "400 INVALID_REQUEST | no worker",
	"HandleRegisterWorker_POST_v1_workers_register/OD27_inner_node_id_duplicate_key":              "400 MALFORMED_JSON | no worker",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/baseline":                                 "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/OD27_trailing_second_value":               "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/OD27_trailing_garbage":                    "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/trailing_whitespace":                      "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/OD27_duplicate_key":                       "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/duplicate_key_case_variant":               "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/unknown_field":                            "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/case_different_key":                       "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/invalid_utf8_in_string":                   "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/null_required_field":                      "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/empty_body":                               "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/oversized_body":                           "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/oversized_trailing_whitespace":            "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/deep_nesting_10000":                       "200  | last_heartbeat_at=\"2026-01-01T12:00:01Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/deep_nesting_10001":                       "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleWorkerHeartbeat_POST_v1_workers_id_heartbeat/number_as_string":                         "400 MALFORMED_JSON | last_heartbeat_at=\"2026-01-01T12:00:00Z\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/baseline":                      "200  | state=\"COMPLETED\" exit_code=0 output=\"ok\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/OD27_trailing_second_value":    "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/OD27_trailing_garbage":         "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/trailing_whitespace":           "200  | state=\"COMPLETED\" exit_code=0 output=\"ok\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/OD27_duplicate_key":            "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/duplicate_key_case_variant":    "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/unknown_field":                 "200  | state=\"COMPLETED\" exit_code=0 output=\"ok\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/case_different_key":            "200  | state=\"COMPLETED\" exit_code=0 output=\"ok\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/invalid_utf8_in_string":        "200  | state=\"COMPLETED\" exit_code=0 output=\"bad�byte\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/null_required_field":           "400 INVALID_REQUEST | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/empty_body":                    "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/oversized_body":                "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/oversized_trailing_whitespace": "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/deep_nesting_10000":            "200  | state=\"COMPLETED\" exit_code=0 output=\"ok\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/deep_nesting_10001":            "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleReportResult_POST_v1_jobs_id_attempts_attempt_id_result/number_as_string":              "400 MALFORMED_JSON | state=\"RUNNING\" exit_code=0 output=\"\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/baseline":                         "200  | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:31Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/OD27_trailing_second_value":       "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/OD27_trailing_garbage":            "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/trailing_whitespace":              "200  | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:31Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/OD27_duplicate_key":               "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/duplicate_key_case_variant":       "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/unknown_field":                    "200  | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:31Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/case_different_key":               "200  | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:31Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/invalid_utf8_in_string":           "409 STALE_ATTEMPT_REJECTED | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/null_required_field":              "400 INVALID_REQUEST | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/empty_body":                       "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/oversized_body":                   "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/oversized_trailing_whitespace":    "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/deep_nesting_10000":               "200  | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:31Z\"",
	"HandleRenewLease_POST_v1_jobs_id_attempts_attempt_id_renew/deep_nesting_10001":               "400 MALFORMED_JSON | state=\"RUNNING\" lease_expires_at=\"2026-01-01T12:00:30Z\"",
	"HandleRegisterNode_POST_v1_nodes_register/baseline":                                          "200  | display_name=\"desk\" hardware.os=\"linux\" hardware.memory_total_bytes=1024",
	"HandleRegisterNode_POST_v1_nodes_register/OD27_trailing_second_value":                        "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/OD27_trailing_garbage":                             "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/trailing_whitespace":                               "200  | display_name=\"desk\" hardware.os=\"linux\" hardware.memory_total_bytes=1024",
	"HandleRegisterNode_POST_v1_nodes_register/OD27_duplicate_key":                                "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/duplicate_key_case_variant":                        "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/unknown_field":                                     "200  | display_name=\"desk\" hardware.os=\"linux\" hardware.memory_total_bytes=1024",
	"HandleRegisterNode_POST_v1_nodes_register/case_different_key":                                "200  | display_name=\"desk\" hardware.os=\"linux\" hardware.memory_total_bytes=1024",
	"HandleRegisterNode_POST_v1_nodes_register/invalid_utf8_in_string":                            "200  | display_name=\"bad�byte\" hardware.os=\"linux\" hardware.memory_total_bytes=1024",
	"HandleRegisterNode_POST_v1_nodes_register/null_required_field":                               "400 INVALID_REQUEST | no node",
	"HandleRegisterNode_POST_v1_nodes_register/empty_body":                                        "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/oversized_body":                                    "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/oversized_trailing_whitespace":                     "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/deep_nesting_10000":                                "200  | display_name=\"desk\" hardware.os=\"linux\" hardware.memory_total_bytes=1024",
	"HandleRegisterNode_POST_v1_nodes_register/deep_nesting_10001":                                "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/number_as_string":                                  "400 MALFORMED_JSON | no node",
	"HandleRegisterNode_POST_v1_nodes_register/nested_hardware_case_variant_duplicate":            "400 MALFORMED_JSON | no node",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/baseline":                                "200  | telemetry.cpu_load_1m_milli=851 telemetry.memory_available_bytes=512",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/OD27_trailing_second_value":              "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/OD27_trailing_garbage":                   "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/trailing_whitespace":                     "200  | telemetry.cpu_load_1m_milli=851 telemetry.memory_available_bytes=512",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/OD27_duplicate_key":                      "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/duplicate_key_case_variant":              "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/unknown_field":                           "200  | telemetry.cpu_load_1m_milli=851 telemetry.memory_available_bytes=512",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/case_different_key":                      "200  | telemetry.cpu_load_1m_milli=851 telemetry.memory_available_bytes=512",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/invalid_utf8_in_string":                  "400 INVALID_REQUEST | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/null_required_field":                     "400 UNSUPPORTED_CONTRACT_VERSION | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/empty_body":                              "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/oversized_body":                          "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/oversized_trailing_whitespace":           "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/deep_nesting_10000":                      "200  | telemetry.cpu_load_1m_milli=851 telemetry.memory_available_bytes=512",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/deep_nesting_10001":                      "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
	"HandleNodeTelemetry_POST_v1_nodes_node_id_telemetry/number_as_string":                        "400 MALFORMED_JSON | telemetry.cpu_load_1m_milli=null telemetry.memory_available_bytes=null",
}
