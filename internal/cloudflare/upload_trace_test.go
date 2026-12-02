package cloudflare

import (
	"bytes"
	"errors"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
)

type traceRoundTripper func(*http.Request) (*http.Response, error)

func (f traceRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestPublicUploadDiagnosticsPreserveFramingAndReportPartialRead(t *testing.T) {
	var logs bytes.Buffer
	ctx := logging.WithLogger(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)))
	client := &http.Client{Transport: traceRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.ContentLength != 1024 || r.GetBody == nil {
			t.Fatalf("changed upload framing: %d", r.ContentLength)
		}
		if _, err := io.CopyN(io.Discard, r.Body, 128); err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return nil, io.ErrUnexpectedEOF
	})}
	_, err := PublicRampRequest(client)(ctx, http.MethodPost, "/__up", bytes.NewReader(make([]byte, 1024)))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
	for _, field := range []string{`"body_read_bytes":128`, `"content_length":1024`, `"response_received":false`} {
		if !strings.Contains(logs.String(), field) {
			t.Fatalf("missing %s in %s", field, logs.String())
		}
	}
}
