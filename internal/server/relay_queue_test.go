package server

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/relaytransport"
)

func TestRelayBlockedWriteCancels(t *testing.T) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	relaytransport.ConfigureReceiveBuffer(udp, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			done <- err
			return
		}
		defer c.CloseNow()
		done <- relayUDPToWebSocket(ctx, c, udp)
	}))
	defer server.Close()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	sender, err := net.DialUDP("udp4", nil, udp.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	// The WS reader intentionally stalls. Filling the relay queues must not
	// prevent shutdown from cancelling the blocked writer.
	data := make([]byte, 4096)
	for i := 0; i < 10000; i++ {
		if _, err = sender.Write(data); err != nil {
			t.Fatal(err)
		}
		if i%50 == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	cancel()
	c.CloseNow()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("relay workers leaked on cancellation")
	}
}

func TestRelayBurstPreservesDatagramBoundariesAndOrder(t *testing.T) {
	udp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	relaytransport.ConfigureReceiveBuffer(udp, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			done <- err
			return
		}
		defer c.CloseNow()
		done <- relayUDPToWebSocket(ctx, c, udp)
	}))
	defer server.Close()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	sender, err := net.DialUDP("udp4", nil, udp.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	for i := 0; i < 128; i++ {
		data := make([]byte, 64+(i%2)*1216)
		for n := range data {
			data[n] = byte(i)
		}
		if _, err = sender.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 128; i++ {
		kind, data, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind != websocket.MessageBinary || len(data) != 64+(i%2)*1216 {
			t.Fatal("datagram boundaries changed", i, len(data))
		}
		for _, b := range data {
			if b != byte(i) {
				t.Fatal("datagram reordered or buffer reused", i)
			}
		}
	}
	cancel()
	c.CloseNow()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("relay did not stop")
	}
}
