package cloudflare

import (
	"context"
	"time"
)

// WaitCandidates waits for the hostname already allocated to a tunnel to
// propagate. It never creates another tunnel. The caller bounds the wait.
func WaitCandidates(ctx context.Context, r Resolver, host, family string, progress func() error) ([]string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if progress != nil {
			if err := progress(); err != nil {
				return nil, err
			}
		}
		ips, err := Candidates(ctx, r, host, family)
		if err == nil {
			return ips, nil
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
