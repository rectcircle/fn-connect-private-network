package client

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

type sharedRelayDial struct{ ticket string }
type sharedRelayDialKey struct{}
type sharedClientRelay struct {
	mu          sync.Mutex
	current     *websocket.Conn
	connections map[*websocket.Conn]bool
	tickets     chan string
	failed      chan error
	ctx         context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	tx, rx      atomic.Uint64
	switches    sync.Mutex
}

func (b *RelayBridge) runShared(ctx context.Context, done chan struct{}, udp *net.UDPConn, initial *websocket.Conn, packets chan relayPacket, ready <-chan struct{}, s *sharedClientRelay) {
	defer close(done)
	defer b.connected.Store(false)
	ctx = s.ctx
	cancel := s.cancel
	defer func() {
		cancel()
		s.mu.Lock()
		for c := range s.connections {
			c.CloseNow()
		}
		s.mu.Unlock()
		s.wg.Wait()
	}()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		readWireGuardDatagrams(ctx, udp, packets, &b.expectedPeer, func(err error) {
			select {
			case s.failed <- err:
			default:
			}
		})
	}()
	b.sharedReader(s, initial, udp)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case packet := <-packets:
				select {
				case <-ready:
				case <-ctx.Done():
					return
				}
				if packet.sourcePort != b.expectedPeer.Load() || time.Since(packet.receivedAt) > 5*time.Second {
					continue
				}
				s.mu.Lock()
				c := s.current
				s.mu.Unlock()
				write, stop := context.WithTimeout(ctx, 10*time.Second)
				err := c.Write(write, websocket.MessageBinary, packet.payload)
				stop()
				if err != nil {
					s.mu.Lock()
					active := c == s.current
					s.mu.Unlock()
					if active {
						select {
						case s.failed <- err:
						default:
						}
						return
					}
					continue
				}
				s.tx.Add(uint64(len(packet.payload)))
			}
		}
	}()
	select {
	case <-ctx.Done():
	case err := <-s.failed:
		if ctx.Err() == nil {
			publishRelayEvent(b.events, err)
		}
	}
}
func (b *RelayBridge) sharedReader(s *sharedClientRelay, c *websocket.Conn, udp *net.UDPConn) {
	c.SetReadLimit(maxRelayDatagramSize)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() { s.mu.Lock(); delete(s.connections, c); s.mu.Unlock() }()
		for {
			kind, data, err := c.Read(s.ctx)
			if err != nil {
				s.mu.Lock()
				active := s.current == c
				s.mu.Unlock()
				if active && s.ctx.Err() == nil {
					select {
					case s.failed <- err:
					default:
					}
				}
				return
			}
			if kind == websocket.MessageText {
				if len(data) == 43 {
					select {
					case s.tickets <- string(data):
					default:
					}
				}
				continue
			}
			if kind != websocket.MessageBinary || len(data) == 0 {
				continue
			}
			port := b.expectedPeer.Load()
			if port == 0 {
				continue
			}
			if _, err = udp.WriteToUDP(data, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)}); err != nil {
				continue
			}
			s.rx.Add(uint64(len(data)))
		}
	}()
}
func (b *RelayBridge) SharedTraffic() (uint64, uint64, bool) {
	b.mu.Lock()
	s := b.shared
	b.mu.Unlock()
	if s == nil {
		return 0, 0, false
	}
	return s.tx.Load(), s.rx.Load(), b.connected.Load()
}
func (b *RelayBridge) SharedPing(ctx context.Context) (time.Duration, error) {
	if b.sharedPing != nil {
		return b.sharedPing(ctx)
	}
	b.mu.Lock()
	s := b.shared
	b.mu.Unlock()
	if s == nil {
		return 0, errors.New("shared relay is inactive")
	}
	s.mu.Lock()
	c := s.current
	s.mu.Unlock()
	start := time.Now()
	err := c.Ping(ctx)
	return time.Since(start), err
}
func (b *RelayBridge) SwitchCloudflare(ctx context.Context, ip string) error {
	b.mu.Lock()
	s := b.shared
	udp := b.udp
	relay := b.relayURL
	b.mu.Unlock()
	if s == nil || !b.connected.Load() {
		return errors.New("shared relay is inactive")
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	wake := context.AfterFunc(s.ctx, cancel)
	defer wake()
	s.switches.Lock()
	defer s.switches.Unlock()
	s.mu.Lock()
	old := s.current
	s.mu.Unlock()
	// A fresh ticket is requested on the existing encrypted control channel.
	select {
	case <-s.tickets:
	default:
	}
	if err := old.Write(ctx, websocket.MessageText, []byte("ticket")); err != nil {
		return err
	}
	var ticket string
	select {
	case ticket = <-s.tickets:
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
	target, _ := url.Parse(relay)
	selection := &cfDialSelection{ips: []string{ip}}
	dial := context.WithValue(context.WithValue(ctx, sharedRelayDialKey{}, sharedRelayDial{ticket}), cloudflareDestinationKey{}, selection)
	dialer := b.sharedDial
	if dialer == nil {
		dialer = func(ctx context.Context, u *url.URL) (*websocket.Conn, error) { return dialRelay(ctx, u, nil) }
	}
	next, err := dialer(dial, target)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		next.CloseNow()
		return s.ctx.Err()
	}
	s.connections[next] = true
	// Add readers under the same lock used by shutdown before waiting for them.
	b.sharedReader(s, next, udp)
	s.mu.Unlock()
	if err = next.Ping(ctx); err != nil {
		next.CloseNow()
		return fmt.Errorf("new relay ping: %w", err)
	}
	s.mu.Lock()
	if s.ctx.Err() != nil {
		s.mu.Unlock()
		next.CloseNow()
		return s.ctx.Err()
	}
	s.current = next
	s.mu.Unlock()
	b.mu.Lock()
	if b.shared == s {
		b.destination = ip
		b.dialIdentity = "shared:" + ip
	}
	b.mu.Unlock()
	old.CloseNow()
	return nil
}
