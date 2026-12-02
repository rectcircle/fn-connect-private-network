package cloudflare

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type pacedDownload struct{ ctx context.Context }

func (b pacedDownload) Read(p []byte) (int, error) {
	select {
	case <-b.ctx.Done():
		return 0, b.ctx.Err()
	case <-time.After(100 * time.Millisecond):
		return min(len(p), 1024), nil
	}
}
func (pacedDownload) Close() error { return nil }

func TestDownloadCountsUnfinishedResponseAndReportsLive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		updates := 0
		request := func(ctx context.Context, method, path string, _ io.Reader) (*http.Response, error) {
			if method != "GET" || path != "/__down?bytes=4194304" {
				t.Fatalf("request %s %s", method, path)
			}
			return &http.Response{StatusCode: 200, Body: pacedDownload{ctx}}, nil
		}
		out := WindowThroughput(t.Context(), request, PublicRampTarget, "test", false, 3*time.Second, func(Sample) error { updates++; return nil })
		if !out.Complete || out.Bytes == 0 || out.Mbps <= 0 || out.ElapsedMS != 3000 || updates < 5 {
			t.Fatalf("result %+v updates %d", out, updates)
		}
	})
}
func TestDownloadShrinksRejectedPublicRequest(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		request := func(ctx context.Context, _ string, path string, _ io.Reader) (*http.Response, error) {
			calls++
			if calls == 1 {
				return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			if path != "/__down?bytes=1048576" {
				t.Fatalf("fallback %s", path)
			}
			return &http.Response{StatusCode: 200, Body: pacedDownload{ctx}}, nil
		}
		out := WindowThroughput(t.Context(), request, PublicRampTarget, "test", false, 3*time.Second, nil)
		if !out.Complete || calls != 2 {
			t.Fatalf("result %+v calls %d", out, calls)
		}
	})
}
func TestDownloadCancellationIsNotSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out := WindowThroughput(ctx, nil, PublicRampTarget, "", false, time.Second, nil)
	if out.Complete || out.Error == "" {
		t.Fatalf("result %+v", out)
	}
}
