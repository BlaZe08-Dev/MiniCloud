package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

// TestMapError_ClientCancelIsNotError (V3-4e1): a request whose context was cancelled (the client hung
// up) is logged at INFO, not ERROR, and the answer is unchanged. Control: any other unmapped error is
// still logged at ERROR.
func TestMapError_ClientCancelIsNotError(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	for _, tc := range []struct {
		err   error
		level string
	}{
		{fmt.Errorf("query: %w", context.Canceled), `"level":"INFO"`},
		{errors.New("something unexpected"), `"level":"ERROR"`},
	} {
		buf.Reset()
		status, code, _ := mapDomainErrorToHTTP(tc.err)
		if status != http.StatusInternalServerError || code != "INTERNAL_ERROR" {
			t.Fatalf("%v: got %d %s, want 500 INTERNAL_ERROR", tc.err, status, code)
		}
		if !strings.Contains(buf.String(), tc.level) {
			t.Fatalf("%v: log %q, want %s", tc.err, buf.String(), tc.level)
		}
	}
}
