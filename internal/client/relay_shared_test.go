package client

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestSharedClientHotSwitchPreservesLocalUDPAndWireGuardBinding(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, e := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if e != nil {
			return
		}
		defer c.CloseNow()
		for {
			kind, data, e := c.Read(r.Context())
			if e != nil {
				return
			}
			if kind == websocket.MessageText {
				data = []byte(strings.Repeat("A", 43))
			}
			if e = c.Write(r.Context(), kind, data); e != nil {
				return
			}
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	target := "ws" + strings.TrimPrefix(server.URL, "http")
	initial, _, err := websocket.Dial(ctx, target, nil)
	if err != nil {
		t.Fatal(err)
	}
	udp, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer udp.Close()
	wg, _ := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer wg.Close()
	root, stop := context.WithCancel(ctx)
	sharedCtx, stopShared := context.WithCancel(root)
	b := &RelayBridge{udp: udp, cancel: stop, done: make(chan struct{}), peerReady: make(chan struct{}), relayURL: target, events: make(chan error, 1)}
	b.connected.Store(true)
	b.BindPeer(uint16(wg.LocalAddr().(*net.UDPAddr).Port))
	s := &sharedClientRelay{current: initial, connections: map[*websocket.Conn]bool{initial: true}, tickets: make(chan string, 1), failed: make(chan error, 2), ctx: sharedCtx, cancel: stopShared}
	b.shared = s
	b.sharedDial = func(ctx context.Context, u *url.URL) (*websocket.Conn, error) {
		if ctx.Value(sharedRelayDialKey{}).(sharedRelayDial).ticket == "" {
			t.Error("missing fresh ticket")
		}
		c, _, e := websocket.Dial(ctx, target, nil)
		return c, e
	}
	go b.runShared(root, b.done, udp, initial, make(chan relayPacket, maxRelayQueue), b.peerReady, s)
	defer b.Stop()
	roundtrip := func() {
		t.Helper()
		wg.SetReadDeadline(time.Now().Add(time.Second))
		wg.WriteToUDP([]byte("encrypted WG data"), udp.LocalAddr().(*net.UDPAddr))
		buffer := make([]byte, 128)
		n, _, e := wg.ReadFromUDP(buffer)
		if e != nil || string(buffer[:n]) != "encrypted WG data" {
			t.Fatal(n, e)
		}
	}
	roundtrip()
	port := udp.LocalAddr().String()
	peer := b.expectedPeer.Load()
	if err = b.SwitchCloudflare(ctx, "103.31.4.209"); err != nil {
		t.Fatal(err)
	}
	roundtrip()
	if udp.LocalAddr().String() != port || b.expectedPeer.Load() != peer || !b.Connected() {
		t.Fatal("hot switch reset WireGuard binding")
	}
	tx, rx, alive := b.SharedTraffic()
	if !alive || tx == 0 || rx == 0 {
		t.Fatal(tx, rx, alive)
	}
	// Failed successor creation must leave the old/current channel carrying data.
	b.sharedDial = func(context.Context, *url.URL) (*websocket.Conn, error) { return nil, context.DeadlineExceeded }
	if err = b.SwitchCloudflare(ctx, "188.114.99.67"); err == nil {
		t.Fatal("failed replacement accepted")
	}
	roundtrip()
}
