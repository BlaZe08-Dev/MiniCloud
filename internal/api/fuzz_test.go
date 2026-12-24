package api

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"net/http/httptest"
	"testing"
	"unicode/utf8"
)

// FuzzDecodeJSONBody fuzzes decodeJSONBody (SubmitJobRequest with AllowInvalidUTF8(false),
// matching POST /v1/jobs, and also default v1 options used by other /v1 routes).
// Seeds stay as normal regression tests in `go test` (RISK-REGISTER-1 Section 2b).
func FuzzDecodeJSONBody(f *testing.F) {
	seeds := [][]byte{
		[]byte(`{}`),
		[]byte(`{"task_type":"echo","payload":{"message":"hello"}}`),
		[]byte(`{"task_type":"echo","payload":{"message":"hello"},"max_attempts":3,"timeout_seconds":30}`),
		[]byte(`{"task_type":"echo","payload":{"a":1,"a":2}}`),
		[]byte(`{"task_type":"echo","payload":{"a":1,"A":2}}`),
		[]byte(`{"task_type":"echo","payload":{}} trailing`),
		[]byte(`{"task_type":"echo","payload":{"msg":"` + "\xff\xfe" + `"}}`),
		[]byte("{\x00}"),
		[]byte(`{"task_type":"echo","payload":{"msg":"\u0000\u2028\u2029<script>"}}`),
		[]byte(`{"task_type":"echo","payload":{"x":1e999}}`),
		[]byte(`{"requirements":{"memory_mb":64,"os":"linux","arch":"amd64"}}`),
		[]byte(`{"requirements":{"o\u017f":"linux"}}`),
		[]byte(``),
		[]byte(`null`),
		[]byte(`[]`),
		[]byte(`"str"`),
		[]byte(`[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[`),
		[]byte(`{"task_type":"echo","payload":` + `{"a":` + `{"b":` + `{"c":1}}}}`),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		// Strict submit path: invalid UTF-8 must be rejected.
		reqStrict := httptest.NewRequest("POST", "/v1/jobs", bytes.NewReader(data))
		var dstStrict SubmitJobRequest
		errStrict := decodeJSONBody(reqStrict, &dstStrict, jsontext.AllowInvalidUTF8(false))
		if errStrict == nil && !utf8.Valid(data) {
			t.Fatalf("strict decodeJSONBody accepted invalid UTF-8 input: %q", data)
		}

		// Default /v1 path: must never panic.
		reqDefault := httptest.NewRequest("POST", "/v1/workers/register", bytes.NewReader(data))
		var dstDefault SubmitJobRequest
		_ = decodeJSONBody(reqDefault, &dstDefault)
	})
}

// FuzzDecodeRequirements fuzzes decodeRequirements on arbitrary raw JSON inputs.
// It verifies no panics and that malformed/unknown flags are mutually exclusive.
func FuzzDecodeRequirements(f *testing.F) {
	seeds := [][]byte{
		[]byte(``),
		[]byte(`null`),
		[]byte(`{}`),
		[]byte(`{"memory_mb":512,"os":"linux","arch":"amd64"}`),
		[]byte(`{"memroy_mb":5}`),
		[]byte(`{"memory_mb":"x"}`),
		[]byte(`{"memory_mb":0}`),
		[]byte(`{"memory_mb":1,"memory_mb":2}`),
		[]byte(`{"o\u017f":"linux"}`),
		[]byte("{\"os\":\"\xff\"}"),
		[]byte("{\"os\":\"a\x00b\"}"),
		[]byte(`{"memory_mb":9223372036854775808}`),
		[]byte(`{} {}`),
		[]byte(`[1,2,3]`),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw []byte) {
		req, malformed, unknown := decodeRequirements(json.RawMessage(raw))
		if malformed && unknown {
			t.Fatalf("both malformed and unknown true for %q", raw)
		}
		if (malformed || unknown) && req != nil {
			t.Fatalf("non-nil req returned with malformed=%v unknown=%v for %q", malformed, unknown, raw)
		}
	})
}
