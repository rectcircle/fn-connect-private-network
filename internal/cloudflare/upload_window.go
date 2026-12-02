package cloudflare

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/logging"
)

// uploadWindow keeps two finite POSTs in flight. Reaching the sampling deadline
// stops scheduling, never cancels a body awaiting its acknowledgement.
func uploadWindow(parent context.Context, request RampRequest, target RampTarget, ip string, budget time.Duration, progress func(Sample) error) Sample {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	started := time.Now()
	var timing sync.Mutex
	var measure, end time.Time
	logger := logging.FromContext(parent, slog.Default()).With("ip", ip, "nas_target", target.NASReceipt)
	type result struct {
		sample   Sample
		err      error
		measured bool
	}
	results := make(chan result, 2)
	var workers sync.WaitGroup
	for lane := 0; lane < 2; lane++ {
		workers.Add(1)
		go func(lane int) {
			defer workers.Done()
			size := 1 << 20
			var smoothed float64
			for ctx.Err() == nil {
				measured := time.Since(started) >= time.Second
				timing.Lock()
				if measured && measure.IsZero() {
					measure = time.Now()
					end = measure.Add(budget)
				}
				expired := !end.IsZero() && !time.Now().Before(end)
				timing.Unlock()
				if expired {
					return
				}
				began := time.Now()
				bounded, stop := context.WithTimeout(ctx, 45*time.Second)
				sample, err := rampSample(bounded, request, target, ip, true, size)
				stop()
				logger.InfoContext(parent, "upload block finished", "lane", lane, "bytes", size, "elapsed_ms", time.Since(began).Milliseconds(), "measured", measured, "mbps", sample.Mbps, "error", err)
				select {
				case results <- result{sample, err, measured}:
				case <-ctx.Done():
					return
				}
				if err != nil {
					return
				}
				seconds := time.Since(began).Seconds()
				if seconds > 0 {
					rate := float64(size) / seconds
					if smoothed == 0 {
						smoothed = rate
					} else {
						smoothed = 0.5*smoothed + 0.5*rate
					}
					next := int(smoothed)
					size = max(256<<10, min(4<<20, max(size/2, min(size*2, next))))
				}
			}
		}(lane)
	}
	done := make(chan struct{})
	go func() { workers.Wait(); close(results); close(done) }()
	defer func() { cancel(); <-done }()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	out := Sample{IP: ip}
	snapshot := func() Sample {
		s := out
		timing.Lock()
		epoch := measure
		timing.Unlock()
		if epoch.IsZero() {
			return s
		}
		s.ElapsedMS = max(0, time.Since(epoch).Milliseconds())
		seconds := time.Since(epoch).Seconds()
		if seconds > 0 {
			s.Mbps = float64(s.Bytes) * 8 / seconds / 1e6
		}
		return s
	}
	for {
		select {
		case <-parent.Done():
			out.Error = parent.Err().Error()
			return out
		case <-tick.C:
			if progress != nil {
				if err := progress(snapshot()); err != nil {
					out.Error = err.Error()
					return out
				}
			}
		case row, ok := <-results:
			if !ok {
				out = snapshot()
				if out.Bytes == 0 {
					out.Error = "上传未完成有效的服务端确认"
					return out
				}
				out.Complete = true
				logger.InfoContext(parent, "upload measurement finished", "bytes", out.Bytes, "sample_ms", out.ElapsedMS, "mbps", out.Mbps, "elapsed_ms", time.Since(started).Milliseconds())
				return out
			}
			if row.err != nil {
				out.Error = fmt.Sprintf("upload failed: %v", row.err)
				return out
			}
			if row.measured {
				out.Bytes += row.sample.Bytes
			}
			if row.sample.Location != "" {
				out.Location = row.sample.Location
			}
		}
	}
}
