package cloudflare

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestUploadWaitsForFinalAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var active, peak atomic.Int32
		var confirmed atomic.Int64
		request := func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
			n := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); n > old; old = peak.Load() {
				if peak.CompareAndSwap(old, n) {
					break
				}
			}
			bytes, err := io.Copy(io.Discard, body)
			if err != nil || method != "POST" {
				t.Errorf("body %v", err)
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(1500 * time.Millisecond):
			}
			confirmed.Add(bytes)
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		began := time.Now()
		out := WindowThroughput(t.Context(), request, PublicRampTarget, "test", true, 2*time.Second, nil)
		if !out.Complete || out.Bytes == 0 || peak.Load() != 2 || active.Load() != 0 || time.Since(began) != 4500*time.Millisecond {
			t.Fatalf("result %+v peak %d elapsed %v", out, peak.Load(), time.Since(began))
		}
		if confirmed.Load() <= out.Bytes {
			t.Fatal("warmup was counted")
		}
	})
}

func TestUploadFailureDoesNotReturnSuccessfulSample(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request := func(ctx context.Context, _ string, _ string, _ io.Reader) (*http.Response, error) {
			time.Sleep(100 * time.Millisecond)
			return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		out := WindowThroughput(t.Context(), request, PublicRampTarget, "", true, time.Second, nil)
		if out.Complete || out.Error == "" {
			t.Fatalf("result %+v", out)
		}
	})
}

func TestRampDoesNotMaskNASReceiptFailure(t *testing.T) {
	request := func(context.Context, string, string, io.Reader) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"X-Fncpn-Upload-Mode": {"chunks-v1"}}, Body: io.NopCloser(strings.NewReader(`{"receivedBytes":1,"totalBytes":1}`))}, nil
	}
	_, err := rampSample(t.Context(), request, NASRampTarget("/test"), "", true, 16<<10)
	var rejection *rampResponseError
	if !errors.As(err, &rejection) {
		t.Fatalf("expected invalid receipt error, got %v", err)
	}
}

func TestUploadPinnedTransportNegotiatesHTTP2AndReusesConnection(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("protocol %s", r.Proto)
		}
		if n, e := io.Copy(io.Discard, r.Body); e != nil || n != 256<<10 {
			t.Errorf("body %d %v", n, e)
		}
		requests.Add(1)
		w.WriteHeader(200)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	u, _ := url.Parse(server.URL)
	transport, err := Transport(u.Hostname(), u.Hostname())
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	transport.TLSClientConfig.RootCAs = roots
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	var reused atomic.Bool
	request := func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) {
			if info.Reused {
				reused.Store(true)
			}
		}})
		r, e := http.NewRequestWithContext(ctx, method, server.URL+path, body)
		if e != nil {
			return nil, e
		}
		return client.Do(r)
	}
	for i := 0; i < 2; i++ {
		if _, e := rampSample(t.Context(), request, PublicRampTarget, "", true, 256<<10); e != nil {
			t.Fatal(e)
		}
	}
	if requests.Load() != 2 || !reused.Load() {
		t.Fatalf("requests %d reused %v", requests.Load(), reused.Load())
	}
}

func TestUploadCancellationJoinsBothRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var active atomic.Int32
		ctx, cancel := context.WithCancel(t.Context())
		request := func(ctx context.Context, _ string, _ string, _ io.Reader) (*http.Response, error) {
			active.Add(1)
			defer active.Add(-1)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		time.AfterFunc(time.Second, cancel)
		out := WindowThroughput(ctx, request, PublicRampTarget, "", true, 10*time.Second, nil)
		if out.Complete || out.Error == "" || active.Load() != 0 {
			t.Fatalf("result %+v active %d", out, active.Load())
		}
	})
}
