package relaytransport

import (
	"bytes"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"
	"time"
)

func TestTCPReceiveBufferKeepsConnectionUsable(t *testing.T) {
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	client, err := net.DialTCP("tcp", nil, listener.Addr().(*net.TCPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, nil))
	ConfigureTCPReceiveBuffer(client, logger)
	_ = client.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := server.Write([]byte("relay")); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 5)
	if _, err := io.ReadFull(client, data); err != nil || string(data) != "relay" {
		t.Fatalf("read after configuration: %q, %v", data, err)
	}
	// A failed request is observable and does not panic or trigger reconnects.
	_ = client.Close()
	ConfigureTCPReceiveBuffer(client, logger)
	if !strings.Contains(log.String(), "set relay TCP receive buffer") {
		t.Fatal("missing failure observation")
	}
}
