package server

import (
	"context"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/netip"
	"slices"
	"testing"
)

func TestCloudflaredEdgeOverrideIsOptionalAndUsesFixedConnectorPort(t *testing.T) {
	for _, tc := range []struct{ ip, want string }{{"", ""}, {"198.41.200.63", "198.41.200.63:7844"}, {"2606:4700:a0::1", "[2606:4700:a0::1]:7844"}} {
		args := cloudflaredArguments(model.CloudflareSettings{Protocol: "http2", IPVersion: "auto", EdgeIP: tc.ip}, "127.0.0.1:9000", 54790)
		i := slices.Index(args, "--edge")
		if tc.want == "" {
			if i != -1 {
				t.Fatal(args)
			}
		} else if i < 0 || args[i+1] != tc.want {
			t.Fatal(args)
		}
		if args[slices.Index(args, "--url")+1] != "http://127.0.0.1:54790" {
			t.Fatal("origin changed", args)
		}
	}
}

func TestCloudflareEdgeOverridePersistsAndCanBeCleared(t *testing.T) {
	dir := t.TempDir()
	service, err := OpenService(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	service.cfResolver = cfTestResolver{}
	cfg := service.Snapshot().Settings.Cloudflare
	cfg.EdgeIP = "198.41.200.63"
	if _, err = service.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &cfg}); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenService(dir, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Snapshot().Settings.Cloudflare.EdgeIP != cfg.EdgeIP {
		t.Fatal("override lost on restart")
	}
	restored.cfResolver = cfTestResolver{}
	cfg.EdgeIP = ""
	if _, err = restored.UpdateNetworks(t.Context(), NetworkUpdate{Cloudflare: &cfg}); err != nil {
		t.Fatal(err)
	}
	restored, err = OpenService(dir, nil, nil)
	if err != nil || restored.Snapshot().Settings.Cloudflare.EdgeIP != "" {
		t.Fatal("automatic selection not restored", err)
	}
}

type cfTestResolver struct{}

func (cfTestResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("198.41.200.63")}, nil
}
