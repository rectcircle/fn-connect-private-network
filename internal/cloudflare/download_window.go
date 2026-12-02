package cloudflare

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/logging"
)

// downloadWindow counts body bytes continuously, including the unfinished final
// response. Request boundaries never reset the measurement or its warmup.
func downloadWindow(parent context.Context, request RampRequest, target RampTarget, ip string, budget time.Duration, progress func(Sample) error) Sample {
	out := Sample{IP: ip}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	logger := logging.FromContext(parent, slog.Default()).With("ip", ip, "nas_target", target.NASReceipt)
	size := 32 << 20
	if !target.NASReceipt {
		size = 4 << 20
	}
	started := time.Now()
	warmup := min(time.Second, budget/5)
	var first, measure, last time.Time
	var warmupBytes int64
	finish := func(reason string) Sample {
		elapsed := time.Since(measure)
		if measure.IsZero() || elapsed <= 0 || out.Bytes == 0 {
			out.Error = "下载未收到足够数据，请重试"
			return out
		}
		out.Mbps = float64(out.Bytes) * 8 / elapsed.Seconds() / 1e6
		out.ElapsedMS = time.Since(started).Milliseconds()
		out.Complete = true
		logger.InfoContext(parent, "download measurement finished", "reason", reason, "bytes", out.Bytes, "warmup_bytes", warmupBytes, "sample_ms", elapsed.Milliseconds(), "elapsed_ms", out.ElapsedMS, "mbps", out.Mbps)
		return out
	}
	buffer := make([]byte, 64<<10)
	for ctx.Err() == nil {
		requestStart := time.Now()
		response, err := request(ctx, http.MethodGet, target.DownloadPath+"?bytes="+strconv.Itoa(size), nil)
		if err != nil {
			if parent.Err() != nil {
				out.Error = parent.Err().Error()
				return out
			}
			if ctx.Err() != nil {
				return finish("window_complete")
			}
			out.Error = err.Error()
			return out
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			logger.WarnContext(parent, "download request rejected", "requested_bytes", size, "status", response.StatusCode)
			if !target.NASReceipt && (response.StatusCode == 403 || response.StatusCode == 413) && size > 256<<10 {
				size /= 4
				continue
			}
			out.Error = fmt.Sprintf("download HTTP %d", response.StatusCode)
			return out
		}
		if _, colo, ok := strings.Cut(response.Header.Get("Cf-Ray"), "-"); ok && len(colo) == 3 {
			out.Location = colo
		}
		closeBody := context.AfterFunc(ctx, func() { response.Body.Close() })
		var received int64
		var readErr error
		for ctx.Err() == nil {
			n, e := response.Body.Read(buffer)
			now := time.Now()
			received += int64(n)
			if n > 0 && first.IsZero() {
				first = now
				measure = now.Add(warmup)
				logger.InfoContext(parent, "download first byte", "requested_bytes", size, "ttfb_ms", now.Sub(requestStart).Milliseconds())
			}
			if !first.IsZero() {
				if now.Before(measure) {
					warmupBytes += int64(n)
				} else {
					out.Bytes += int64(n)
				}
				elapsed := now.Sub(measure)
				if elapsed > 0 {
					out.Mbps = float64(out.Bytes) * 8 / elapsed.Seconds() / 1e6
				}
				out.ElapsedMS = now.Sub(started).Milliseconds()
				if progress != nil && now.Sub(last) >= 250*time.Millisecond {
					last = now
					if err := progress(out); err != nil {
						closeBody()
						response.Body.Close()
						out.Error = err.Error()
						return out
					}
				}
			}
			if e != nil {
				readErr = e
				break
			}
		}
		closeBody()
		response.Body.Close()
		logger.InfoContext(parent, "download response finished", "requested_bytes", size, "received_bytes", received, "elapsed_ms", time.Since(requestStart).Milliseconds(), "error", readErr)
		if parent.Err() != nil {
			out.Error = parent.Err().Error()
			return out
		}
		if ctx.Err() != nil {
			return finish("window_complete")
		}
		if readErr != nil && readErr != io.EOF {
			out.Error = readErr.Error()
			return out
		}
		if received != int64(size) {
			out.Error = fmt.Sprintf("download incomplete: received %d/%d bytes", received, size)
			return out
		}
	}
	if parent.Err() != nil {
		out.Error = parent.Err().Error()
		return out
	}
	return finish("window_complete")
}
