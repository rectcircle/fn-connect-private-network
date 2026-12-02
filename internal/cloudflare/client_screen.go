package cloudflare

import (
	"context"
	"sync"
	"time"
)

func ScreenClientCandidates(ctx context.Context, ips []string, probe func(context.Context, string) (ClientProbe, error), report func(int, int) error) ([]ClientProbe, error) {
	return ScreenCandidates(ctx, ips, 3, 8*time.Second, probe, report)
}

func ScreenCandidates(ctx context.Context, ips []string, workers int, timeout time.Duration, probe func(context.Context, string) (ClientProbe, error), report func(int, int) error) ([]ClientProbe, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		value ClientProbe
		err   error
	}
	jobs := make(chan string)
	results := make(chan result)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var group sync.WaitGroup
		for range workers {
			group.Add(1)
			go func() {
				defer group.Done()
				for ip := range jobs {
					check, stop := context.WithTimeout(ctx, timeout)
					value, err := probe(check, ip)
					stop()
					select {
					case results <- result{value, err}:
					case <-ctx.Done():
						return
					}
				}
			}()
		}
		group.Add(1)
		go func() {
			defer group.Done()
			defer close(jobs)
			for _, ip := range ips {
				select {
				case jobs <- ip:
				case <-ctx.Done():
					return
				}
			}
		}()
		group.Wait()
		close(results)
	}()
	defer func() { cancel(); <-done }()
	var valid []ClientProbe
	checked := 0
	for {
		select {
		case <-ctx.Done():
			return valid, ctx.Err()
		case r, ok := <-results:
			if !ok {
				return valid, nil
			}
			checked++
			if r.err == nil {
				valid = append(valid, r.value)
			}
			if err := report(checked, len(valid)); err != nil {
				return nil, err
			}
		}
	}
}

// ScreenPublicCandidates applies the same access-side screening budget on NAS and Mac.
func ScreenPublicCandidates(ctx context.Context, ips []string, probe func(context.Context, string) (ClientProbe, error), report func(int, int) error) ([]ClientProbe, error) {
	return ScreenCandidates(ctx, ips, 25, time.Second, probe, report)
}
