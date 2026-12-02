package client

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/rectcircle/fn-connect-private-network/internal/logging"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/relaytransport"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

const (
	defaultRelayListenAddress = "127.0.0.1:0"
	maxRelayDatagramSize      = 65535
	maxRelayQueue             = 256
	// maxRelayBackoff caps the exponential reconnect backoff so a NAS that stays
	// unreachable never tightens its reconnect cadence back below this floor.
	maxRelayBackoff = 30 * time.Second
	// healthyRelayDuration is the minimum a relay session must survive before the
	// reconnect backoff is reset to its initial value. Only a session that lasts
	// this long indicates a genuinely healthy link; short-lived sessions (NAS
	// powered off, gateway rate-limiting) keep the backoff climbing instead of
	// resetting it to 1s and flooding the gateway with 429-inducing requests.
	healthyRelayDuration = 15 * time.Second
)

type CookieProvider func() ([]Cookie, error)

type relayPacket struct {
	sourcePort uint32
	payload    []byte
	receivedAt time.Time
}

type RelayBridge struct {
	sharedPing    func(context.Context) (time.Duration, error)
	shared        *sharedClientRelay
	sharedDial    func(context.Context, *url.URL) (*websocket.Conn, error)
	ListenAddress string
	Logger        *slog.Logger
	mu            sync.Mutex
	cancel        context.CancelFunc
	udp           *net.UDPConn
	done          chan struct{}
	peerReady     chan struct{}
	relayURL      string
	destination   string
	dialIdentity  string
	cookies       CookieProvider
	expectedPeer  atomic.Uint32
	events        chan error
	connected     atomic.Bool
	sessionEpoch  atomic.Uint64
}

func (b *RelayBridge) Start(
	requestContext context.Context,
	relayURL string,
	cookies CookieProvider,
	onCookies ...func([]Cookie, []Cookie) error,
) (string, error) {
	parsed, err := url.Parse(relayURL)
	if err != nil ||
		(parsed.Scheme != "ws" && parsed.Scheme != "wss") ||
		parsed.Host == "" {
		return "", errors.New("invalid relay URL")
	}
	if cookies == nil {
		if err := model.ValidateCloudflareRelayURL(relayURL); err != nil {
			return "", err
		}
	}
	b.mu.Lock()
	if b.cancel != nil &&
		b.relayURL == relayURL &&
		b.dialIdentity == relayDestination(requestContext) &&
		b.connected.Load() {
		endpoint := b.udp.LocalAddr().String()
		b.mu.Unlock()
		return endpoint, nil
	}
	b.stopLocked()
	b.mu.Unlock()

	logger := logging.FromContext(requestContext, b.logger()).With("relay_url", model.SafeURL(relayURL))
	logger.Info("relay WebSocket connecting")
	connection, err := dialRelay(requestContext, parsed, cookies, onCookies...)
	if err != nil {
		return "", fmt.Errorf("connect relay: %w", err)
	}
	logger.Info("relay WebSocket established")
	listenAddress := valueOrDefault(b.ListenAddress, defaultRelayListenAddress)
	udpAddress, err := net.ResolveUDPAddr("udp", listenAddress)
	if err != nil {
		connection.CloseNow()
		return "", fmt.Errorf("resolve local relay address: %w", err)
	}
	udp, err := net.ListenUDP("udp", udpAddress)
	if err != nil {
		connection.CloseNow()
		return "", fmt.Errorf("listen for local WireGuard: %w", err)
	}

	relaytransport.ConfigureReceiveBuffer(udp, logger)
	b.mu.Lock()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	peerReady := make(chan struct{})
	b.peerReady = peerReady
	b.cancel = cancel
	b.udp = udp
	b.done = done
	b.relayURL = relayURL
	b.dialIdentity = relayDestination(requestContext)
	b.destination = actualRelayDestination(requestContext)
	b.cookies = cookies
	b.expectedPeer.Store(0)
	if b.events == nil {
		b.events = make(chan error, 1)
	}
	events := b.events
	b.connected.Store(true)
	b.mu.Unlock()

	logger.Info("relay bridge ready", "udp_endpoint", udp.LocalAddr().String())
	if _, ok := requestContext.Value(sharedRelayDialKey{}).(sharedRelayDial); ok && cookies == nil {
		sharedCtx, sharedCancel := context.WithCancel(ctx)
		shared := &sharedClientRelay{cancel: sharedCancel, current: connection, connections: map[*websocket.Conn]bool{connection: true}, tickets: make(chan string, 1), failed: make(chan error, 2), ctx: sharedCtx}
		b.mu.Lock()
		b.shared = shared
		b.mu.Unlock()
		go b.runShared(ctx, done, udp, connection, make(chan relayPacket, maxRelayQueue), peerReady, shared)
	} else {
		go b.run(ctx, done, udp, connection, parsed, cookies, events, peerReady, onCookies...)
	}
	return udp.LocalAddr().String(), nil
}

func (b *RelayBridge) BindPeer(port uint16) error {
	if port == 0 {
		return errors.New("WireGuard listen port is required")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.expectedPeer.Store(uint32(port))
	if b.peerReady != nil {
		select {
		case <-b.peerReady:
		default:
			close(b.peerReady)
		}
	}
	return nil
}

func (b *RelayBridge) Events() <-chan error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.events == nil {
		b.events = make(chan error, 1)
	}
	return b.events
}

func (b *RelayBridge) Stop() {
	b.mu.Lock()
	b.stopLocked()
	b.mu.Unlock()
}

func (b *RelayBridge) Connected() bool {
	return b.connected.Load()
}

func (b *RelayBridge) stopLocked() {
	if b.cancel == nil {
		return
	}
	cancel := b.cancel
	udp := b.udp
	done := b.done
	relayURL := b.relayURL
	b.cancel = nil
	b.shared = nil
	b.udp = nil
	b.done = nil
	b.relayURL = ""
	b.cookies = nil
	b.expectedPeer.Store(0)
	b.sessionEpoch.Add(1)
	b.connected.Store(false)
	cancel()
	_ = udp.Close()
	<-done
	b.logger().Info("relay bridge stopped", "relay_url", model.SafeURL(relayURL))
}

func (b *RelayBridge) run(
	ctx context.Context,
	done chan struct{},
	udp *net.UDPConn,
	initial *websocket.Conn,
	relayURL *url.URL,
	cookies CookieProvider,
	events chan error,
	peerReady <-chan struct{},
	onCookies ...func([]Cookie, []Cookie) error,
) {
	defer close(done)
	defer func() { b.sessionEpoch.Add(1); b.connected.Store(false) }()
	logger := b.logger().With("relay_url", model.SafeURL(relayURL.String()))
	packets := make(chan relayPacket, maxRelayQueue)
	go readWireGuardDatagrams(ctx, udp, packets, &b.expectedPeer, func(err error) {
		if ctx.Err() == nil {
			failure := model.WithOperation(model.WrapError(model.ErrorUnavailable, "local WireGuard receive failed", false, err), "relay.udp_read")
			b.logFailure(failure)
			publishRelayEvent(events, failure)
		}
	})

	connection := initial
	backoff := time.Second
	for ctx.Err() == nil {
		b.connected.Store(true)
		sessionStart := time.Now()
		sessionErr := runRelaySession(ctx, connection, udp, packets, &b.expectedPeer, peerReady)
		connection.CloseNow()
		b.sessionEpoch.Add(1)
		b.connected.Store(false)
		if ctx.Err() != nil {
			return
		}
		// Only a session that survived long enough counts as healthy and resets
		// the backoff. A session that dies almost immediately — a NAS that is off
		// or a gateway that is rate-limiting still completes the WSS handshake
		// but drops the session right away — would otherwise reset backoff to 1s
		// on every connect, producing a 1s-per-request reconnect storm that trips
		// the gateway's 429 rate limit.
		if time.Since(sessionStart) >= healthyRelayDuration {
			backoff = time.Second
		}
		failure := model.WithOperation(model.NormalizeError(sessionErr, model.ErrorUnavailable, "relay session disconnected", true), "relay.session")
		b.logFailure(failure)
		publishRelayEvent(events, failure)
		if cookies == nil {
			return
		} // CF addresses are dynamic: let the coordinator refetch configuration.
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff + retryJitter(backoff)):
			}
			logger.Info("relay WebSocket reconnecting", "backoff_ms", backoff.Milliseconds())
			dialContext, cancel := context.WithTimeout(ctx, 15*time.Second)
			next, dialErr := dialRelay(dialContext, relayURL, cookies, onCookies...)
			cancel()
			if dialErr != nil {
				b.logFailure(dialErr)
				publishRelayEvent(events, dialErr)
				if !model.AsError(dialErr).Retryable {
					return
				}
				if backoff < maxRelayBackoff {
					backoff *= 2
					if backoff > maxRelayBackoff {
						backoff = maxRelayBackoff
					}
				}
				continue
			}
			connection = next
			logger.Info("relay WebSocket reconnected")
			publishRelayEvent(events, nil)
			break
		}
	}
}

func (b *RelayBridge) logFailure(err error) {
	b.logger().Error("relay connection failed", logging.ErrorAttrs(err)...)
}

func (b *RelayBridge) logger() *slog.Logger {
	if b.Logger != nil {
		return b.Logger
	}
	return slog.Default()
}

func readWireGuardDatagrams(
	ctx context.Context,
	udp *net.UDPConn,
	packets chan<- relayPacket,
	expectedPeer *atomic.Uint32,
	onError ...func(error),
) {
	report := func(err error) {
		for _, callback := range onError {
			callback(err)
		}
	}
	buffer := make([]byte, maxRelayDatagramSize)
	for {
		if err := udp.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			report(err)
			return
		}
		size, address, err := udp.ReadFromUDP(buffer)
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				if ctx.Err() != nil {
					return
				}
				continue
			}
			report(err)
			return
		}
		if !address.IP.IsLoopback() {
			continue
		}
		peer := expectedPeer.Load()
		if peer != 0 && uint32(address.Port) != peer {
			continue
		}
		// applyPlan can emit the initiation before it returns the allocated port.
		// Retain only bounded handshake initiations until BindPeer authenticates
		// their local source port; never forward unbound application datagrams.
		if peer == 0 && (size != 148 || binary.LittleEndian.Uint32(buffer[:4]) != 1) {
			continue
		}
		packet := relayPacket{
			sourcePort: uint32(address.Port),
			payload:    append([]byte(nil), buffer[:size]...),
			receivedAt: time.Now(),
		}
		select {
		case packets <- packet:
		default:
		}
	}
}

func runRelaySession(
	parent context.Context,
	connection *websocket.Conn,
	udp *net.UDPConn,
	packets <-chan relayPacket,
	expectedPeer *atomic.Uint32,
	peerReady <-chan struct{},
) error {
	connection.SetReadLimit(maxRelayDatagramSize)
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	errs := make(chan error, 2)
	go func() {
		for {
			select {
			case <-ctx.Done():
				errs <- ctx.Err()
				return
			case packet := <-packets:
				select {
				case <-peerReady:
				case <-ctx.Done():
					errs <- ctx.Err()
					return
				}
				if packet.sourcePort != expectedPeer.Load() {
					continue
				}
				queued := time.Since(packet.receivedAt)
				if queued > 5*time.Second {
					continue
				}
				writeContext, writeCancel := context.WithTimeout(ctx, 10*time.Second)
				err := connection.Write(
					writeContext,
					websocket.MessageBinary,
					packet.payload,
				)
				writeCancel()
				if err != nil {
					errs <- fmt.Errorf("write relay websocket: %w", err)
					return
				}
			}
		}
	}()
	go func() {
		for {
			messageType, payload, err := connection.Read(ctx)
			if err != nil {
				errs <- fmt.Errorf("read relay websocket: %w", err)
				return
			}
			if messageType != websocket.MessageBinary {
				errs <- errors.New("relay returned a non-binary message")
				return
			}
			port := expectedPeer.Load()
			if port == 0 {
				continue
			}
			destination := &net.UDPAddr{
				IP:   net.IPv4(127, 0, 0, 1),
				Port: int(port),
			}
			_, writeErr := udp.WriteToUDP(payload, destination)
			if err := writeErr; err != nil {
				errs <- fmt.Errorf("write WireGuard UDP datagram: %w", err)
				return
			}
		}
	}()
	err := <-errs
	cancel()
	connection.CloseNow()
	return err
}

func dialRelay(
	ctx context.Context,
	target *url.URL,
	cookies CookieProvider,
	onCookies ...func([]Cookie, []Cookie) error,
) (*websocket.Conn, error) {
	if cookies == nil {
		if err := model.ValidateCloudflareRelayURL(target.String()); err != nil {
			return nil, err
		}
		if selection, ok := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection); ok {
			var failures []error
			for index, ip := range selection.ips {
				one := &cfDialSelection{ips: []string{ip}}
				budget := 10 * time.Second
				if deadline, ok := ctx.Deadline(); ok && (selection.network != "" || selection.quick != nil) {
					budget = min(budget, time.Until(deadline)/time.Duration(len(selection.ips)-index))
				}
				attempt, stop := context.WithTimeout(context.WithValue(ctx, cloudflareDestinationKey{}, one), budget)
				connection, err := dialRelayOnce(attempt, target, nil)
				stop()
				if err == nil {
					selection.mu.Lock()
					selection.actual = ip
					selection.colo = one.colo
					selection.mu.Unlock()
					return connection, nil
				}
				failures = append(failures, err)
				if ctx.Err() != nil || isAdmissionFailure(err) {
					break
				}
			}
			return nil, errors.Join(failures...)
		}
		return dialRelayOnce(ctx, target, nil)
	}
	records, err := cookies()
	if err != nil {
		return nil, fmt.Errorf("load relay cookies: %w", err)
	}
	connection, err := dialRelayOnce(ctx, target, records, onCookies...)
	if err == nil || model.AsError(err).Code != model.ErrorAuthRequired {
		return connection, err
	}
	current, loadErr := cookies()
	if loadErr != nil {
		return nil, errors.Join(err, loadErr)
	}
	if len(current) > 0 && !slices.Equal(records, current) {
		return dialRelayOnce(ctx, target, current, onCookies...)
	}
	return nil, err
}

func newRelayTransport() *fnosTrustTransport {
	transport := newFNOSTransport(nil)
	for _, base := range []*http.Transport{transport.system, transport.fnos} {
		dial := base.DialContext
		base.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			connection, err := dial(ctx, network, address)
			if err == nil {
				if tcp, ok := connection.(*net.TCPConn); ok {
					relaytransport.ConfigureTCPReceiveBuffer(tcp, nil)
				}
			}
			return connection, err
		}
	}
	return transport
}

func dialRelayOnce(
	ctx context.Context,
	target *url.URL,
	records []Cookie,
	onCookies ...func([]Cookie, []Cookie) error,
) (*websocket.Conn, error) {
	headers := make(http.Header)
	headers.Set("X-FnCPN-Client-Version", version.Current)
	if shared, ok := ctx.Value(sharedRelayDialKey{}).(sharedRelayDial); ok {
		headers.Set("X-FnCPN-Relay-Mode", "shared")
		if shared.ticket != "" {
			headers.Set("X-FnCPN-Relay-Ticket", shared.ticket)
		}
	}
	originScheme := "http"
	if target.Scheme == "wss" {
		originScheme = "https"
	}
	headers.Set("Origin", originScheme+"://"+target.Host)
	if header := cookieHeaderForURL(records, target); header != "" {
		headers.Set("Cookie", header)
	}
	connection, response, err := websocket.Dial(
		ctx,
		target.String(),
		&websocket.DialOptions{
			HTTPHeader:      headers,
			CompressionMode: websocket.CompressionDisabled,
			HTTPClient: &http.Client{
				Transport:     relayTransportForContext(ctx),
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			},
		},
	)
	var cookieErr error
	if response != nil && len(response.Cookies()) > 0 {
		set, setErr := newCookieSet(records)
		cookieErr = setErr
		if setErr == nil && set.ApplyResponse(response) {
			for _, save := range onCookies {
				if save != nil {
					cookieErr = errors.Join(cookieErr, save(records, set.Records()))
				}
			}
		}
	}
	if cookieErr != nil {
		if connection != nil {
			connection.CloseNow()
		}
		failure := model.WithOperation(cookieErr, "credentials.save_relay_response")
		failure.HTTPStatus = response.StatusCode
		return nil, failure
	}
	if err != nil {
		operation := "relay.handshake " + model.SafeURL(target.String())
		if response != nil {
			failure := HTTPResponseError(response, operation, err)
			// Gateway login failures do not carry an application version.
			if failure.Code != model.ErrorAuthRequired {
				if serverVersion := response.Header.Get("X-FnCPN-Version"); serverVersion != "" {
					if checkErr := version.Check(version.Current, serverVersion); checkErr != nil {
						return nil, checkErr
					}
				}
			}
			return nil, failure
		}
		message := "FN Connect relay is unavailable"
		if model.ValidateCloudflareRelayURL(target.String()) == nil {
			message = "Cloudflare 隧道暂不可用"
		}
		return nil, model.WithOperation(model.NormalizeError(
			err,
			model.ErrorUnavailable,
			message,
			true,
		), operation)
	}
	if response != nil {
		serverVersion := response.Header.Get("X-FnCPN-Version")
		if serverVersion != "" || strings.HasSuffix(target.Path, "/relay/v1/wireguard") {
			if checkErr := version.Check(version.Current, serverVersion); checkErr != nil {
				if connection != nil {
					connection.CloseNow()
				}
				if response.Body != nil {
					response.Body.Close()
				}
				return nil, checkErr
			}
		}
	}
	if _, ok := ctx.Value(sharedRelayDialKey{}).(sharedRelayDial); ok && (response == nil || response.Header.Get("X-FnCPN-Relay-Mode") != "shared") {
		connection.CloseNow()
		return nil, errors.New("服务端未确认共享转发会话，请更新 fnOS 服务端")
	}
	if selection, _ := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection); selection != nil && response != nil {
		_, colo, ok := strings.Cut(response.Header.Get("Cf-Ray"), "-")
		if ok && len(colo) == 3 && strings.Trim(colo, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
			selection.mu.Lock()
			selection.colo = colo
			selection.mu.Unlock()
		}
	}
	return connection, nil
}

func retryJitter(backoff time.Duration) time.Duration {
	window := backoff / 4
	if window <= 0 {
		return 0
	}
	return time.Duration(time.Now().UnixNano() % int64(window))
}

func publishRelayEvent(events chan error, err error) {
	if events == nil {
		return
	}
	select {
	case events <- err:
	default:
		// Report the latest state, especially a terminal rejection after a
		// transient disconnect, instead of losing it behind a queued event.
		select {
		case <-events:
		default:
		}
		select {
		case events <- err:
		default:
		}
	}
}

func RelayURL(fnID string) (string, error) {
	normalized, err := normalizeFNID(fnID)
	if err != nil {
		return "", err
	}
	return "wss://" + normalized + ".fnos.net" +
		gatewayApplicationPath + "/relay/v1/wireguard", nil
}

func cookieHeaderForURL(cookies []Cookie, target *url.URL) string {
	normalized := append([]Cookie(nil), cookies...)
	for index := range normalized {
		if normalized[index].Domain == "" {
			normalized[index].Domain = target.Hostname()
			normalized[index].HostOnly = true
		}
	}
	set, err := newCookieSet(normalized)
	if err != nil {
		return ""
	}
	return set.Header(target)
}

// SessionEpoch changes whenever the underlying relay session ends.
func (b *RelayBridge) SessionEpoch() uint64 { return b.sessionEpoch.Load() }

func relayTransportForContext(ctx context.Context) *fnosTrustTransport {
	t := newRelayTransport()
	pinnedRelayTransport(ctx, t)
	return t
}

func relayDestination(ctx context.Context) string {
	v, _ := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	if v == nil {
		return ""
	}
	if _, ok := ctx.Value(sharedRelayDialKey{}).(sharedRelayDial); ok {
		return "shared:" + strings.Join(v.ips, ",")
	}
	return strings.Join(v.ips, ",")
}
func actualRelayDestination(ctx context.Context) string {
	v, _ := ctx.Value(cloudflareDestinationKey{}).(*cfDialSelection)
	if v == nil {
		return ""
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.actual
}

func (b *RelayBridge) CloudflareDestination() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cookies == nil && b.connected.Load() {
		return b.destination
	}
	return ""
}
