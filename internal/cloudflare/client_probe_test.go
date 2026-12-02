package cloudflare

import (
	"bytes"
	"context"
	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
)

func TestClientProbeRequiresNASProofAndRealWebSocketPong(t *testing.T) {
	for _, forged := range []bool{false, true} {
		t.Run(strconv.FormatBool(forged), func(t *testing.T) {
			key := bytes.Repeat([]byte{3}, 32)
			var upgrades atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-FnCPN-Version", version.Current)
				if r.URL.Path == model.SpeedTestPath+"/download" {
					stamp, _ := strconv.ParseInt(r.Header.Get("X-FnCPN-Time"), 10, 64)
					proof := model.SpeedTestResponseProof(key, "test", "GET", r.URL.Path, stamp, r.Header.Get("X-FnCPN-Test-Nonce"))
					if forged {
						proof = "wrong"
					}
					w.Header().Set("X-FnCPN-Test-Proof", proof)
					w.Write(make([]byte, 1024))
					return
				}
				upgrades.Add(1)
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				_, _, _ = conn.Read(r.Context())
			}))
			defer server.Close()
			headers := http.Header{"X-Fncpn-Device": {"test"}, "X-Fncpn-Time": {"123"}}
			value, err := ProbeClientEntry(context.Background(), server.Client(), server.URL, headers, "127.0.0.1", key)
			if forged {
				if err == nil || upgrades.Load() != 0 {
					t.Fatal("forged response accepted", err, upgrades.Load())
				}
			} else {
				if err != nil || upgrades.Load() != 1 || value.RTT <= 0 {
					t.Fatal(value, err, upgrades.Load())
				}
			}
		})
	}
}
