package server

import (
	"github.com/rectcircle/fn-connect-private-network/internal/model"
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
