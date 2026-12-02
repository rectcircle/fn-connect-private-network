package server

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/relaytransport"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
	"golang.org/x/sync/semaphore"
)

const (
	maxRelayDatagramSize = 65535
	maxRelayConnections  = 256
)

type relayHandler struct {
	shared  sharedRelayRegistry
	network interface {
		NetworkSnapshot() model.ServerNetworkSnapshot
	}
	logger    *slog.Logger
	slots     chan struct{}
	anonymous bool
}

func newRelayHandler(
	network interface {
		NetworkSnapshot() model.ServerNetworkSnapshot
	},
	logger *slog.Logger,
) *relayHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return &relayHandler{
		network: network,
		logger:  logger,
		slots:   make(chan struct{}, maxRelayConnections),
	}
}

func (h *relayHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("X-FnCPN-Version", version.Current)
	if h.anonymous {
		if err := version.Check(request.Header.Get("X-FnCPN-Client-Version"), version.Current); err != nil {
			writeHTTPError(h.logger, writer, request, err)
			return
		}
	}
	userID := request.Header.Get("X-Trim-Userid")
	if userID == "" && !h.anonymous {
		writeHTTPError(h.logger, writer, request, model.NewError(model.ErrorAuthRequired, "authenticated user is required", false))
		return
	}
	if h.network == nil {
		writeHTTPError(h.logger, writer, request, model.NewError(model.ErrorUnavailable, "server network provider is unavailable", true))
		return
	}
	snapshot := h.network.NetworkSnapshot()
	if !snapshot.Fresh {
		writeHTTPError(h.logger, writer, request, model.WrapError(model.ErrorUnavailable, "server network status is stale", true, snapshot.LastError))
		return
	}
	status := snapshot.Network
	if !status.Active || status.Degraded || status.ListenPort == 0 {
		writeHTTPError(h.logger, writer, request, model.NewError(model.ErrorUnavailable, "server network is inactive, degraded, or has no listen port", true))
		return
	}
	select {
	case h.slots <- struct{}{}:
		defer func() { <-h.slots }()
	default:
		writeHTTPError(h.logger, writer, request, model.NewError(model.ErrorResourceExhausted, "relay connection limit reached", true))
		return
	}

	if request.Header.Get("X-FnCPN-Relay-Mode") == "shared" {
		h.serveShared(writer, request, status.ListenPort)
		return
	}

	udp, err := net.DialUDP("udp", nil, &net.UDPAddr{
		IP:   net.IPv4(127, 0, 0, 1),
		Port: int(status.ListenPort),
	})
	if err != nil {
		writeHTTPError(h.logger, writer, request, model.WithOperation(
			model.WrapError(model.ErrorUnavailable, "cannot open relay UDP socket", true, err), "relay.udp_open"))
		return
	}
	defer udp.Close()
	relaytransport.ConfigureReceiveBuffer(udp, h.logger)
	logger := logging.FromContext(request.Context(), h.logger)
	logger.Info("relay WebSocket upgrade requested", "wireguard_port", status.ListenPort)

	// This endpoint only transports WireGuard ciphertext. Gateway authentication
	// identifies the user; WireGuard authenticates devices and protects plaintext.
	// Origin is not a native-client identity and FN Connect rewrites Host. Do not
	// require an Origin match here; retain authentication and resource limits.
	tracked, ok := writer.(*errorResponseWriter)
	if !ok {
		tracked = &errorResponseWriter{ResponseWriter: writer}
	}
	connection, err := websocket.Accept(tracked, request, &websocket.AcceptOptions{
		CompressionMode:    websocket.CompressionDisabled,
		InsecureSkipVerify: true, // Disables the library's Origin check, not TLS.
	})
	if err != nil {
		failure := model.WithOperation(model.WrapError(model.ErrorProtocol, "invalid WebSocket upgrade", false, err), "relay.upgrade")
		failure.HTTPStatus = tracked.status
		failure.RequestID = model.SafeRequestID(writer.Header().Get("X-Request-ID"))
		tracked.logged = true
		h.logger.Error("accept relay websocket", logging.ErrorAttrs(failure)...)
		return
	}
	defer connection.CloseNow()
	connection.SetReadLimit(maxRelayDatagramSize)
	started := time.Now()
	logger.Info("relay session established", "wireguard_port", status.ListenPort)

	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	if h.anonymous {
		service, ok := h.network.(*Service)
		if !ok {
			return
		}
		policyCtx, cleanup, err := service.registerCloudflareRelay(ctx, uint16(udp.LocalAddr().(*net.UDPAddr).Port))
		if err != nil {
			_ = connection.Close(websocket.StatusInternalError, "Cloudflare TCP policy unavailable")
			return
		}
		defer cleanup()
		ctx = policyCtx
	}
	errorsChannel := make(chan error, 2)
	go func() {
		errorsChannel <- relayWebSocketToUDP(
			ctx,
			connection,
			udp,
			func() time.Duration {
				if h.anonymous {
					return 90 * time.Second
				}
				return 0
			}(),
		)
	}()
	go func() {
		hooks := relayQueueHooks{}
		if h.anonymous {
			hooks.pressure = func(check func() bool) {
				h.network.(*Service).setCloudflareQueuePressure(uint16(udp.LocalAddr().(*net.UDPAddr).Port), check)
			}
			hooks.beforeSend = func(packet []byte) error {
				if len(packet) >= 4 && binary.LittleEndian.Uint32(packet[:4]) == 2 {
					_, err := h.network.(*Service).applyCloudflarePolicy(context.WithValue(ctx, policyForceKey{}, true), h.network.(*Service).cfRuntimeSettings(), false)
					return err
				}
				return nil
			}
		}
		errorsChannel <- relayUDPToWebSocket(ctx, connection, udp, hooks)
	}()
	bridgeError := <-errorsChannel
	cancel()
	_ = udp.Close()
	if !expectedRelayClose(bridgeError) {
		failure := model.WithOperation(model.NormalizeError(bridgeError, model.ErrorUnavailable, "relay session failed", true), "relay.session")
		failure.RequestID = model.SafeRequestID(writer.Header().Get("X-Request-ID"))
		h.logger.Error("relay session failed", logging.ErrorAttrs(failure)...)
		_ = connection.Close(websocket.StatusInternalError, "relay session failed")
	} else {
		_ = connection.Close(websocket.StatusNormalClosure, "relay closed")
	}
	logger.Info("relay session ended", "normal", expectedRelayClose(bridgeError),
		"elapsed_ms", time.Since(started).Milliseconds())
}

func relayWebSocketToUDP(
	ctx context.Context,
	connection *websocket.Conn,
	udp *net.UDPConn,
	idleTimeout ...time.Duration,
) error {
	for {
		readCtx := ctx
		cancel := func() {}
		if len(idleTimeout) > 0 && idleTimeout[0] > 0 {
			readCtx, cancel = context.WithTimeout(ctx, idleTimeout[0])
		}
		messageType, payload, err := connection.Read(readCtx)
		cancel()
		if err != nil {
			return fmt.Errorf("read relay websocket: %w", err)
		}
		if messageType != websocket.MessageBinary {
			return errors.New("relay accepts binary datagrams only")
		}
		if len(payload) == 0 || len(payload) > maxRelayDatagramSize {
			return fmt.Errorf("invalid relay datagram size %d", len(payload))
		}
		if _, err := udp.Write(payload); err != nil {
			return fmt.Errorf("write relay UDP datagram: %w", err)
		}
	}
}

func relayUDPToWebSocket(
	ctx context.Context,
	connection *websocket.Conn,
	udp *net.UDPConn,
	hooks ...relayQueueHooks,
) error {
	ctx, cancel := context.WithCancel(ctx)
	packets := make(chan relayQueuedPacket, 256)
	if len(hooks) > 0 && hooks[0].pressure != nil {
		hooks[0].pressure(func() bool { return len(packets)*100 >= cap(packets)*80 })
	}
	budget := semaphore.NewWeighted(relayQueueByteLimit)
	readDone := make(chan struct{})
	readError := make(chan error, 1)
	wake := context.AfterFunc(ctx, func() { _ = udp.SetReadDeadline(time.Now()) })
	go func() {
		defer close(readDone)
		defer close(packets)
		buffer := make([]byte, maxRelayDatagramSize)
		for {
			if ctx.Err() != nil {
				return
			}
			if err := udp.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				readError <- err
				return
			}
			size, err := udp.Read(buffer)
			if err != nil {
				if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
					continue
				}
				readError <- fmt.Errorf("read relay UDP datagram: %w", err)
				return
			}
			if size == 0 {
				continue
			}
			if err := budget.Acquire(ctx, int64(size)); err != nil {
				return
			}
			packet := relayQueuedPacket{data: append([]byte(nil), buffer[:size]...)}
			select {
			case packets <- packet:
			case <-ctx.Done():
				budget.Release(int64(size))
				return
			}
		}
	}()
	defer func() { cancel(); _ = udp.SetReadDeadline(time.Now()); <-readDone; wake() }()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case packet, ok := <-packets:
			if !ok {
				select {
				case err := <-readError:
					return err
				default:
					return ctx.Err()
				}
			}
			if len(hooks) > 0 && hooks[0].beforeSend != nil {
				if err := hooks[0].beforeSend(packet.data); err != nil {
					return err
				}
			}
			writeContext, stop := context.WithTimeout(ctx, 10*time.Second)
			err := connection.Write(writeContext, websocket.MessageBinary, packet.data)
			stop()
			budget.Release(int64(len(packet.data)))
			if err != nil {
				return fmt.Errorf("write relay websocket: %w", err)
			}
		}
	}
}

const relayQueueByteLimit = 1 << 20

type relayQueuedPacket struct {
	data []byte
}

func expectedRelayClose(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed) {
		return true
	}
	status := websocket.CloseStatus(err)
	return status == websocket.StatusNormalClosure ||
		status == websocket.StatusGoingAway
}

type relayQueueHooks struct {
	beforeSend func([]byte) error
	pressure   func(func() bool)
}
