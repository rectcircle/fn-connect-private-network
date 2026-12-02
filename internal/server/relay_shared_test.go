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
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type staticNetworkStatus struct {
	status model.ServerPrivilegedStatus
}

func (s staticNetworkStatus) NetworkSnapshot() model.ServerNetworkSnapshot {
	return model.ServerNetworkSnapshot{Network: s.status, Fresh: true}
}

func TestSharedRelayHandoverKeepsUDPAndIsolatesClients(t *testing.T) {
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	ports := make(chan int, 16)
	go func() {
		b := make([]byte, 65535)
		for {
			n, a, e := udp.ReadFromUDP(b)
			if e != nil {
				return
			}
			ports <- a.Port
			udp.WriteToUDP(b[:n], a)
		}
	}()
	h := newRelayHandler(staticNetworkStatus{status: model.ServerPrivilegedStatus{Active: true, ListenPort: uint16(udp.LocalAddr().(*net.UDPAddr).Port)}}, nil)
	server := httptest.NewServer(h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dial := func(ticket string) *websocket.Conn {
		t.Helper()
		headers := http.Header{"X-Trim-Userid": {"user"}, "X-FnCPN-Relay-Mode": {"shared"}}
		if ticket != "" {
			headers.Set("X-FnCPN-Relay-Ticket", ticket)
		}
		c, _, e := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: headers})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.CloseNow() })
		return c
	}
	send := func(c *websocket.Conn) int {
		t.Helper()
		if e := c.Write(ctx, websocket.MessageBinary, []byte("WG ciphertext")); e != nil {
			t.Fatal(e)
		}
		_, _, e := c.Read(ctx)
		if e != nil {
			t.Fatal(e)
		}
		return <-ports
	}
	old := dial("")
	first := send(old)
	if err = old.Write(ctx, websocket.MessageText, []byte("ticket")); err != nil {
		t.Fatal(err)
	}
	_, token, err := old.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next := dial(string(token))
	second := send(next)
	if first != second {
		t.Fatal("handover changed UDP endpoint", first, second)
	}
	// The old channel receives the same return packet during the brief overlap.
	kind, data, err := old.Read(ctx)
	if err != nil || kind != websocket.MessageBinary || string(data) != "WG ciphertext" {
		t.Fatal(kind, string(data), err)
	}
	other := dial("")
	if port := send(other); port == first {
		t.Fatal("unrelated client joined UDP session")
	}
	_, response, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"X-Trim-Userid": {"user"}, "X-FnCPN-Relay-Mode": {"shared"}, "X-FnCPN-Relay-Ticket": {string(token)}}})
	if err == nil || response.StatusCode != http.StatusForbidden {
		t.Fatal("reused ticket accepted", err)
	}
	// Historical clients keep the binary-only relay contract and separate UDP.
	legacy, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"X-Trim-Userid": {"user"}, "X-FnCPN-Client-Version": {"1.1.0"}}})
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.CloseNow()
	if port := send(legacy); port == first {
		t.Fatal("legacy relay merged with shared session")
	}
	old.CloseNow()
	if port := send(next); port != first {
		t.Fatal("closing old socket destroyed shared UDP", port, first)
	}
	if err = next.Write(ctx, websocket.MessageText, []byte("ticket")); err != nil {
		t.Fatal(err)
	}
	_, token, err = next.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h.shared.mu.Lock()
	expired := h.shared.tickets[string(token)]
	expired.expires = time.Now().Add(-time.Second)
	h.shared.tickets[string(token)] = expired
	h.shared.mu.Unlock()
	_, response, err = websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"X-Trim-Userid": {"user"}, "X-FnCPN-Relay-Mode": {"shared"}, "X-FnCPN-Relay-Ticket": {string(token)}}})
	if err == nil || response.StatusCode != 403 {
		t.Fatal("expired ticket accepted", err)
	}
	if port := send(next); port != first {
		t.Fatal("rejected ticket broke established session")
	}

}
