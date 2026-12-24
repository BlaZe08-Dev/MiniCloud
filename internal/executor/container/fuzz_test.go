package container

import (
	"testing"
)

const fuzzAllowedImage = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

// FuzzDecodeAndValidate fuzzes the container payload JSON decoder and validator.
// Seeds stay as normal regression tests in `go test` (RISK-REGISTER-1 Section 2b).
func FuzzDecodeAndValidate(f *testing.F) {
	cfg := Config{AllowedImages: []string{fuzzAllowedImage}}
	seeds := [][]byte{
		[]byte(`{}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["echo","hi"]}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["sh","-c","true"],"env":{"FOO":"bar"},"limits":{"cpus_milli":1000,"pids":64,"tmpfs_mb":16}}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["echo"],"env":{"A":null}}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["echo"],"extra":1}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["echo"],"Image":"x"}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["echo"],"limits":{"cpus_milli":1e3}}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["echo"],"limits":{"tmpfs_mb":16.0}}`),
		[]byte(`{"image":"-bad@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec","command":["x"]}`),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["a\u0000b"]}`),
		[]byte("{\"image\":\"" + fuzzAllowedImage + "\",\"command\":[\"\xff\"]}"),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["x"]} trailing`),
		[]byte(`null`),
		[]byte(``),
		[]byte(`{"image":"` + fuzzAllowedImage + `","command":["x"],"limits":null}`),
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := DecodeAndValidate(data, cfg)
		if err != nil {
			return
		}
		if p.Image != fuzzAllowedImage {
			t.Fatalf("accepted non-allowlisted image %q from %q", p.Image, data)
		}
		if vErr := ValidatePayload(p, cfg); vErr != nil {
			t.Fatalf("DecodeAndValidate accepted payload that ValidatePayload rejected: %v (input=%q)", vErr, data)
		}
	})
}
