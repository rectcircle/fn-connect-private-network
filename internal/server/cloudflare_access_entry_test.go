//go:build !windows

package server

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestCFAccessCacheHalfHourExpiryNetworkScopeAndNoSlidingExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := experimentServer(t)
		network := "one"
		s.cfEntryNetwork = func() string { return network }
		calls := 0
		s.cfEntryRank = func(context.Context, func(string) error) ([]string, error) {
			calls++
			return []string{"104.27.2.163", "188.114.99.67"}, nil
		}
		emit := func(string) error { return nil }
		_, err := s.prepareCFAccess(t.Context(), emit)
		if err != nil {
			t.Fatal(err)
		}
		original := s.cfEntryCache.Completed
		time.Sleep(29 * time.Minute)
		_, err = s.prepareCFAccess(t.Context(), emit)
		if err != nil || calls != 1 || s.cfEntryCache.Completed != original {
			t.Fatal("reuse renewed expiry", calls, err)
		}
		time.Sleep(time.Minute)
		_, err = s.prepareCFAccess(t.Context(), emit)
		if err != nil || calls != 2 {
			t.Fatal("30-minute cache did not expire", calls, err)
		}
		network = "two"
		_, err = s.prepareCFAccess(t.Context(), emit)
		if err != nil || calls != 3 {
			t.Fatal("network cache leaked", calls, err)
		}
	})
}

func TestCFAccessBatchPinsFreshEntryBeyondExpiryWithoutReverification(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := experimentServer(t)
		calls := 0
		s.cfEntryRank = func(context.Context, func(string) error) ([]string, error) {
			calls++
			return []string{"104.27.2.163", "188.114.99.67"}, nil
		}
		run := &cfAccessRun{}
		ctx := context.WithValue(t.Context(), cfAccessRunKey{}, run)
		hosts := []string{}
		destinations := []string{}
		s.cfLatency = func(_ context.Context, c *http.Client, origin string, _ []byte) (time.Duration, error) {
			hosts = append(hosts, origin)
			// The transport pins the same IP; inspect it through the run selection later.
			return time.Millisecond, nil
		}
		emit := func(string) error { return nil }
		for i := 0; i < 2; i++ {
			ip, err := s.cfAccessEntry(ctx, []string{"a.trycloudflare.com", "b.trycloudflare.com"}, emit)
			if err != nil {
				t.Fatal(err)
			}
			destinations = append(destinations, ip)
			time.Sleep(31 * time.Minute)
		}
		if calls != 1 || !reflect.DeepEqual(destinations, []string{"104.27.2.163", "104.27.2.163"}) || len(hosts) != 0 {
			t.Fatal(calls, destinations, hosts)
		}
		s.cfEntryNetwork = func() string { return "changed" }
		if _, err := s.prepareCFAccess(ctx, emit); err == nil {
			t.Fatal("batch continued after network change")
		}
	})
}

func TestCFAccessVerificationFallsBackWithinRankedListWithoutRetestingSpeed(t *testing.T) {
	s := experimentServer(t)
	calls := 0
	s.cfEntryRank = func(context.Context, func(string) error) ([]string, error) {
		calls++
		return []string{"104.27.2.163", "188.114.99.67"}, nil
	}
	s.cfLatency = func(_ context.Context, c *http.Client, origin string, _ []byte) (time.Duration, error) {
		// First candidate gets rejected on the second host; second must verify both.
		calls++
		if calls == 3 {
			return 0, errors.New("not routed")
		}
		return time.Millisecond, nil
	}
	ip, err := s.cfAccessEntry(t.Context(), []string{"a.trycloudflare.com", "b.trycloudflare.com"}, func(string) error { return nil })
	if err != nil || ip != "188.114.99.67" || calls != 5 {
		t.Fatal(ip, err, calls)
	}
}

func TestCFAccessFailureInvalidatesCacheAndStopsComparisons(t *testing.T) {
	s := experimentServer(t)
	s.cfEntryCache = cfAccessCache{Network: "test-network", Completed: time.Now(), IPs: []string{"104.27.2.163"}}
	s.cfEntryHealth = func(context.Context, string) error { return errors.New("offline") }
	if err := s.checkCFAccess(t.Context(), "test-network", "104.27.2.163"); err == nil || len(s.cfEntryCache.IPs) != 0 {
		t.Fatal("dead access entry retained", err)
	}
}

func TestCFAccessForceRefreshBypassesCacheAndRetainsIncumbent(t *testing.T) {
	s := experimentServer(t)
	network := s.accessNetwork()
	s.cfEntryCache = cfAccessCache{Network: network, Completed: time.Now(), IPs: []string{"104.27.2.163"}, Metrics: map[string]cfAccessMetrics{"104.27.2.163": {Download: 20, Upload: 5}}}
	calls := 0
	s.cfEntryRank = func(context.Context, func(string) error) ([]string, error) {
		calls++
		return []string{"104.27.2.163"}, nil
	}
	emit := func(string) error { return nil }
	if _, err := s.prepareCFAccess(t.Context(), emit); err != nil || calls != 0 {
		t.Fatal(err, calls)
	}
	s.forceCFAccessRefresh()
	if len(s.cfEntryCache.IPs) != 1 || !s.cfEntryCache.Completed.IsZero() {
		t.Fatal("force refresh lost incumbent")
	}
	if _, err := s.prepareCFAccess(t.Context(), emit); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	s.cfLatency = func(context.Context, *http.Client, string, []byte) (time.Duration, error) {
		return time.Millisecond, nil
	}
	messages := []string{}
	if _, err := s.cfAccessEntry(t.Context(), []string{"a.trycloudflare.com"}, func(message string) error { messages = append(messages, message); return nil }); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, message := range messages {
		if strings.Contains(message, "已选择测试访问入口 · 104.27.2.163 · 下载 20.00 Mbps · 上传 5.00 Mbps") {
			found = true
		}
	}
	if !found {
		t.Fatal(messages)
	}
}

func TestCFAccessCachedEntryIsVerifiedOnlyOncePerRun(t *testing.T) {
	s := experimentServer(t)
	s.cfEntryCache = cfAccessCache{Network: s.accessNetwork(), Completed: time.Now(), IPs: []string{"104.16.230.132"}}
	ctx := context.WithValue(t.Context(), cfAccessRunKey{}, &cfAccessRun{})
	calls := 0
	s.cfEntryHealth = func(context.Context, string) error {
		calls++
		return nil
	}
	for range 3 {
		if _, err := s.cfAccessEntry(ctx, []string{"a.trycloudflare.com", "b.trycloudflare.com"}, func(string) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("cache must verify access side once, got %d checks", calls)
	}
}
