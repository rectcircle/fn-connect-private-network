package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// Only the body reader updates byte counts; only this handler writes SSE. The
// clock starts at the NAS's first received bytes, independently of Mac buffering.
func (s *PrivateAPIService) receiveTimedUpload(ctx context.Context, w http.ResponseWriter, r *http.Request, controller *http.ResponseController) {
	s.receiveTimedUploadFor(ctx, w, r, controller, 10*time.Second, 8<<30)
}
func (s *PrivateAPIService) receiveTimedUploadFor(ctx context.Context, w http.ResponseWriter, r *http.Request, controller *http.ResponseController, duration time.Duration, limit int64) {
	base := slog.Default()
	if s.store != nil && s.store.logger != nil {
		base = s.store.logger
	}
	nonce := r.Header.Get("X-FnCPN-Test-Nonce")
	if len(nonce) > 12 {
		nonce = nonce[:12]
	}
	logger := logging.FromContext(ctx, base).With("test_id", nonce)
	wallStarted := time.Now()
	completionFlushed := false
	logger.InfoContext(ctx, "timed upload started", "duration_ms", duration.Milliseconds())
	var mu sync.Mutex
	var stats model.SpeedTestStats
	var started, endedAt time.Time
	first := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		buffer := make([]byte, 64<<10)
		for {
			n, err := r.Body.Read(buffer)
			now := time.Now()
			mu.Lock()
			if n > 0 && started.IsZero() {
				started = now
				close(first)
			}
			stats.TotalBytes += int64(n)
			if !started.IsZero() && now.Sub(started) < duration {
				stats.Bytes += int64(n)
			}
			exhausted := stats.TotalBytes >= limit
			if err != nil || exhausted {
				endedAt = now
			}
			mu.Unlock()
			if exhausted {
				done <- fmt.Errorf("达到 8 GiB 流量上限，未测满 10 秒")
				return
			}
			if err != nil {
				done <- err
				return
			}
			if ctx.Err() != nil {
				done <- ctx.Err()
				return
			}
		}
	}()
	snapshot := func() model.SpeedTestStats {
		mu.Lock()
		defer mu.Unlock()
		v := stats
		if !started.IsZero() {
			until := time.Now()
			if !endedAt.IsZero() {
				until = endedAt
			}
			v.ElapsedMS = min(duration.Milliseconds(), until.Sub(started).Milliseconds())
		}
		return v
	}
	defer func() {
		v := snapshot()
		logger.InfoContext(ctx, "timed upload finished", "wall_elapsed_ms", time.Since(wallStarted).Milliseconds(), "received_bytes", v.TotalBytes, "sample_bytes", v.Bytes, "sample_elapsed_ms", v.ElapsedMS, "completion_flushed", completionFlushed)
	}()
	send := func(event string, value any) error {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if _, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return err
		}
		err = controller.Flush()
		if event == "complete" {
			completionFlushed = err == nil
			logger.InfoContext(ctx, "timed upload completion flushed", "error", err)
		}
		if err != nil {
			logger.WarnContext(ctx, "timed upload response failed", "event", event, "error", err)
		}
		return err
	}
	// A read deadline interrupts an idle body without cancelling the final SSE write.
	stopReader := func() { _ = controller.SetReadDeadline(time.Now()); <-done }
	// Let the peer receive the final event and stop sending before interrupting
	// request reads. An immediate read timeout can reset a still-active HTTP body.
	finishReader := func() {
		if !completionFlushed {
			stopReader()
			return
		}
		grace := time.NewTimer(2 * time.Second)
		defer grace.Stop()
		select {
		case err := <-done:
			logger.InfoContext(ctx, "timed upload sender finished", "clean_eof", err == io.EOF)
		case <-ctx.Done():
			stopReader()
		case <-grace.C:
			logger.InfoContext(ctx, "timed upload sender drain expired")
			stopReader()
		}
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	var timer *time.Timer
	var deadline <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			stopReader()
			return
		case <-first:
			first = nil
			mu.Lock()
			remaining := time.Until(started.Add(duration))
			mu.Unlock()
			timer = time.NewTimer(max(0, remaining))
			deadline = timer.C
		case err := <-done:
			v := snapshot()
			if v.ElapsedMS >= duration.Milliseconds() && v.Bytes > 0 && v.TotalBytes < limit {
				_ = send("complete", v)
			} else {
				message := "上传未满 10 秒就已结束"
				if err != nil {
					message += ": " + err.Error()
				}
				_ = send("error", map[string]string{"message": message})
			}
			return
		case <-deadline:
			v := snapshot()
			if v.TotalBytes >= limit {
				_ = send("error", map[string]string{"message": "达到 8 GiB 流量上限，未测满 10 秒"})
			} else if v.Bytes > 0 && v.ElapsedMS >= duration.Milliseconds() {
				v.ElapsedMS = duration.Milliseconds()
				_ = send("complete", v)
			} else {
				_ = send("error", map[string]string{"message": "上传未满 10 秒就已结束"})
			}
			finishReader()
			return
		case <-ticker.C:
			if err := send("progress", snapshot()); err != nil {
				stopReader()
				return
			}
		}
	}
}
