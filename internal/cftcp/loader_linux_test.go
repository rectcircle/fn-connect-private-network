//go:build linux

package cftcp

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/cilium/ebpf"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
	"time"
)

// Explicit opt-in: registers the algorithm but never changes system defaults,
// routes or existing sockets. The test always detaches on exit.
func TestKernelRegistration(t *testing.T) {
	if os.Getenv("FNCPN_TEST_BPF") != "1" {
		t.Skip("set FNCPN_TEST_BPF=1 on a supported Linux kernel")
	}
	c := &Controller{}
	defer c.Close()
	if err := c.Configure((model.CloudflareTCPSettings{Algorithm: "fncpn"}).WithDefaults()); err != nil {
		var v *ebpf.VerifierError
		if errors.As(err, &v) {
			t.Logf("%+v", v)
		}
		t.Fatal(err)
	}
}

func TestKernelTransferPreservesDataAndBaseline(t *testing.T) {
	kernelTransfer(t, (model.CloudflareTCPSettings{Algorithm: "fncpn"}).WithDefaults(), false)
}
func TestKernelTransferCanGrowAboveBaseline(t *testing.T) {
	cfg := (model.CloudflareTCPSettings{Algorithm: "fncpn"}).WithDefaults()
	cfg.WindowBytes = 64 << 10
	kernelTransfer(t, cfg, true)
}
func kernelTransfer(t *testing.T, cfg model.CloudflareTCPSettings, expectGrowth bool) {
	if os.Getenv("FNCPN_TEST_BPF") != "1" {
		t.Skip("set FNCPN_TEST_BPF=1 on Linux")
	}

	c := &Controller{}
	defer c.Close()
	if err := c.Configure(cfg); err != nil {
		t.Fatal(err)
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan error, 1)
	sent := make([]byte, 32<<20)
	for i := range sent {
		sent[i] = byte(i * 31)
	}
	go func() {
		connection, e := listener.AcceptTCP()
		if e != nil {
			done <- e
			return
		}
		defer connection.Close()
		_ = connection.SetDeadline(time.Now().Add(20 * time.Second))
		_ = connection.SetWriteBuffer(16 << 20)
		raw, e := connection.SyscallConn()
		if e != nil {
			done <- e
			return
		}
		var sockErr error
		e = raw.Control(func(fd uintptr) {
			sockErr = unix.SetsockoptString(int(fd), unix.IPPROTO_TCP, unix.TCP_CONGESTION, "fncpn_cf")
		})
		if e != nil || sockErr != nil {
			done <- errors.Join(e, sockErr)
			return
		}
		var info *unix.TCPInfo
		maxPacing := uint64(0)
		for offset := 0; offset < len(sent); offset += 64 << 10 {
			_, e = connection.Write(sent[offset:min(offset+(64<<10), len(sent))])
			if e != nil {
				done <- e
				return
			}
			e = raw.Control(func(fd uintptr) { info, sockErr = unix.GetsockoptTCPInfo(int(fd), unix.IPPROTO_TCP, unix.TCP_INFO) })
			if e != nil || sockErr != nil {
				done <- errors.Join(e, sockErr)
				return
			}
			maxPacing = max(maxPacing, info.Pacing_rate)
		}
		if expectGrowth && maxPacing <= cfg.PacingBPS {
			targets, _ := c.Targets()
			t.Logf("targets: %+v", targets)
			done <- fmt.Errorf("never grew above baseline: peak=%d baseline=%d TCP=%+v", maxPacing, cfg.PacingBPS, info)
			return
		}
		t.Logf("peak pacing=%d", maxPacing)

		if info.Pacing_rate < cfg.PacingBPS {
			done <- fmt.Errorf("pacing %d below baseline %d", info.Pacing_rate, cfg.PacingBPS)
			return
		}
		t.Logf("target socket cwnd=%d MSS=%d pacing=%d", info.Snd_cwnd, info.Snd_mss, info.Pacing_rate)
		done <- nil
	}()
	dialer := net.Dialer{Control: func(network, address string, c syscall.RawConn) error {
		var err error
		e := c.Control(func(fd uintptr) { err = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_RCVBUF, 16<<20) })
		return errors.Join(e, err)
	}}
	rawConnection, err := dialer.DialContext(t.Context(), "tcp4", listener.Addr().String())
	var connection *net.TCPConn
	if err == nil {
		connection = rawConnection.(*net.TCPConn)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_ = connection.SetReadBuffer(16 << 20)
	_ = connection.SetDeadline(time.Now().Add(20 * time.Second))
	received, err := io.ReadAll(connection)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(sent, received) {
		t.Fatal("TCP payload corrupted or incomplete")
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
}
