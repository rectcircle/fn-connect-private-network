package cloudflare

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptrace"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

const PublicSpeedHost = "speed.cloudflare.com"

// RampRequest performs one authenticated NAS request or one public edge request.
type RampRequest func(context.Context, string, string, io.Reader) (*http.Response, error)

type RampTarget struct {
	DownloadPath string
	UploadPath   string
	NASReceipt   bool
}

var PublicRampTarget = RampTarget{DownloadPath: "/__down", UploadPath: "/__up"}

func NASRampTarget(path string) RampTarget {
	return RampTarget{DownloadPath: path + "/download", UploadPath: path + "/upload", NASReceipt: true}
}

func PublicRampRequest(client *http.Client) RampRequest {
	return func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, "https://"+PublicSpeedHost+path, body)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("Content-Type", "application/octet-stream")
		if method != http.MethodPost {
			return client.Do(req)
		}
		counted := &countedUploadBody{ReadCloser: req.Body}
		req.Body = counted
		started := time.Now()
		response, err := client.Do(req)
		logging.FromContext(ctx, slog.Default()).InfoContext(ctx, "public upload exchange finished", "content_length", req.ContentLength, "body_read_bytes", counted.bytes.Load(), "elapsed_ms", time.Since(started).Milliseconds(), "response_received", response != nil, "error", err)
		return response, err
	}
}

// Count reads without changing Content-Length, replay behavior or request framing.
type countedUploadBody struct {
	io.ReadCloser
	bytes atomic.Int64
}

func (b *countedUploadBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.bytes.Add(int64(n))
	return n, err
}

// WindowThroughput shares the same timed measurement engine as entry selection.
func WindowThroughput(parent context.Context, request RampRequest, target RampTarget, ip string, upload bool, budget time.Duration, progress func(Sample) error) Sample {
	return measureRamp(parent, request, target, ip, upload, budget, progress)
}

func measureRamp(parent context.Context, request RampRequest, target RampTarget, ip string, upload bool, budget time.Duration, progress func(Sample) error) Sample {
	if !upload {
		return downloadWindow(parent, request, target, ip, budget, progress)
	}
	return uploadWindow(parent, request, target, ip, budget, progress)
}

type rampResponseError struct{ message string }

func (e *rampResponseError) Error() string { return e.message }

func rampSample(ctx context.Context, request RampRequest, target RampTarget, ip string, upload bool, size int) (Sample, error) {
	method, path := http.MethodGet, target.DownloadPath
	query := "?bytes=" + strconv.Itoa(size)
	var body io.Reader
	if upload {
		method, path = http.MethodPost, target.UploadPath
		body = bytes.NewReader(make([]byte, size))
		if target.NASReceipt {
			query = "?chunkBytes=" + strconv.Itoa(size)
		}
	}
	start := time.Now()
	var reused atomic.Bool
	logger := logging.FromContext(ctx, slog.Default())
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			reused.Store(info.Reused)
			if upload {
				logger.InfoContext(ctx, "upload connection acquired", "ip", ip, "requested_bytes", size, "connection_reused", info.Reused, "was_idle", info.WasIdle, "idle_ms", info.IdleTime.Milliseconds(), "elapsed_ms", time.Since(start).Milliseconds())
			}
		},
		TLSHandshakeDone: func(state tls.ConnectionState, err error) {
			if upload {
				logger.InfoContext(ctx, "upload TLS handshake finished", "ip", ip, "tls_version", state.Version, "cipher_suite", state.CipherSuite, "alpn", state.NegotiatedProtocol, "elapsed_ms", time.Since(start).Milliseconds(), "error", err)
			}
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if upload {
				logger.InfoContext(ctx, "upload request written", "ip", ip, "requested_bytes", size, "elapsed_ms", time.Since(start).Milliseconds(), "error", info.Err)
			}
		},
		GotFirstResponseByte: func() {
			if upload {
				logger.InfoContext(ctx, "upload first response byte", "ip", ip, "elapsed_ms", time.Since(start).Milliseconds())
			}
		},
	})
	response, err := request(ctx, method, path+query, body)
	if err != nil {
		logger.WarnContext(ctx, "throughput HTTP request failed", "ip", ip, "upload", upload, "requested_bytes", size, "connection_reused", reused.Load(), "elapsed_ms", time.Since(start).Milliseconds(), "error", err)
		return Sample{}, err
	}
	defer response.Body.Close()
	defer func() {
		logging.FromContext(ctx, slog.Default()).InfoContext(ctx, "throughput HTTP response", "upload", upload, "requested_bytes", size, "protocol", response.Proto, "connection_reused", reused.Load(), "status", response.StatusCode, "elapsed_ms", time.Since(start).Milliseconds())
	}()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Sample{}, &rampResponseError{fmt.Sprintf("speed test HTTP %d", response.StatusCode)}
	}
	elapsed := time.Since(start)
	if !upload {
		n, err := io.Copy(io.Discard, io.LimitReader(response.Body, int64(size)+1))
		if err != nil {
			return Sample{}, err
		}
		if n != int64(size) {
			return Sample{}, fmt.Errorf("download incomplete: received %d/%d bytes", n, size)
		}
		elapsed = time.Since(start)
	} else if target.NASReceipt {
		var receipt model.SpeedTestStats
		if response.Header.Get("X-FnCPN-Upload-Mode") != "chunks-v1" {
			return Sample{}, &rampResponseError{"NAS did not confirm finite upload"}
		}
		if err := json.NewDecoder(io.LimitReader(response.Body, 4096)).Decode(&receipt); err != nil || receipt.Bytes != int64(size) || receipt.TotalBytes != int64(size) {
			return Sample{}, &rampResponseError{"NAS upload receipt is invalid"}
		}
	} else {
		if _, err := io.Copy(io.Discard, io.LimitReader(response.Body, 4096)); err != nil {
			return Sample{}, err
		}
	}
	elapsed = time.Since(start)
	colo := ""
	if _, suffix, ok := strings.Cut(response.Header.Get("Cf-Ray"), "-"); ok && len(suffix) == 3 {
		colo = suffix
	}
	return Sample{IP: ip, Location: colo, Bytes: int64(size), ElapsedMS: elapsed.Milliseconds(), Mbps: float64(size) * 8 / elapsed.Seconds() / 1e6, Complete: true}, nil
}
