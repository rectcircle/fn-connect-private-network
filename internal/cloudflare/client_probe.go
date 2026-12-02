package cloudflare

import (
	"context"
	"errors"
	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
	"io"
	"net/http"
	"time"
)

type ClientProbe struct {
	IP, Location string
	RTT          time.Duration
}

// Validate the real NAS identity through a pinned, normally verified TLS
// connection, then verify the real relay's WebSocket Ping/Pong (no WG data).
func ProbeClientEntry(ctx context.Context, client *http.Client, origin string, headers http.Header, ip string, key []byte) (ClientProbe, error) {
	out := ClientProbe{IP: ip}
	began := time.Now()
	path := model.SpeedTestPath + "/download"
	req, err := http.NewRequestWithContext(ctx, "GET", origin+path+"?bytes=1024", nil)
	if err != nil {
		return out, err
	}
	req.Header = headers.Clone()
	req.Header.Set("X-FnCPN-Test-Nonce", model.NewSpeedTestNonce())
	response, err := client.Do(req)
	if err != nil {
		return out, err
	}
	func() {
		defer response.Body.Close()
		if response.StatusCode != 200 {
			err = errors.New("NAS identity probe rejected")
			return
		}
		if err = version.Check(version.Current, response.Header.Get("X-FnCPN-Version")); err != nil {
			return
		}
		if err = model.VerifySpeedTestResponse(key, req.Header, response.Header, "GET", path); err != nil {
			return
		}
		var data []byte
		data, err = io.ReadAll(io.LimitReader(response.Body, 1025))
		if err == nil && len(data) != 1024 {
			err = errors.New("incomplete NAS probe")
		}
	}()
	if err != nil {
		return out, err
	}
	wsHeaders := http.Header{"X-FnCPN-Client-Version": {version.Current}}
	conn, upgrade, err := websocket.Dial(ctx, "wss://"+req.URL.Host+"/relay/v1/wireguard", &websocket.DialOptions{HTTPClient: client, HTTPHeader: wsHeaders, CompressionMode: websocket.CompressionDisabled})
	if err != nil {
		if upgrade != nil && upgrade.Body != nil {
			upgrade.Body.Close()
		}
		return out, err
	}
	defer conn.CloseNow()
	if err = version.Check(version.Current, upgrade.Header.Get("X-FnCPN-Version")); err != nil {
		return out, err
	}
	readCtx := conn.CloseRead(ctx)
	if err = conn.Ping(readCtx); err != nil {
		return out, err
	}
	out.RTT = time.Since(began)
	out.Location, _ = Trace(ctx, req.URL.Hostname(), ip)
	return out, nil
}
