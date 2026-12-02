package server

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// A ticket authorizes attaching to one existing ciphertext forwarding session.
// It is sent only over that session's TLS channel, expires after 15 seconds and
// is consumed once. It never identifies or combines unrelated WireGuard peers.
type sharedRelayTicket struct {
	session *sharedRelaySession
	expires time.Time
}
type sharedRelayRegistry struct {
	mu      sync.Mutex
	tickets map[string]sharedRelayTicket
}
type sharedRelayMember struct {
	conn   *websocket.Conn
	queue  chan []byte
	cancel context.CancelFunc
}
type sharedRelaySession struct {
	owner   string
	mu      sync.Mutex
	udp     *net.UDPConn
	ctx     context.Context
	cancel  context.CancelFunc
	members map[*sharedRelayMember]bool
	done    chan struct{}
	port    uint16
	cleanup func()
}

func (h *relayHandler) serveShared(w http.ResponseWriter, r *http.Request, port uint16) {
	var session *sharedRelaySession
	ticket := r.Header.Get("X-FnCPN-Relay-Ticket")
	if ticket != "" {
		h.shared.mu.Lock()
		v, ok := h.shared.tickets[ticket]
		delete(h.shared.tickets, ticket)
		h.shared.mu.Unlock()
		if !ok || time.Now().After(v.expires) || v.session.port != port || (!h.anonymous && v.session.owner != r.Header.Get("X-Trim-Userid")) {
			http.Error(w, "invalid relay handover ticket", http.StatusForbidden)
			return
		}
		session = v.session
	} else {
		udp, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(port)})
		if err != nil {
			http.Error(w, "relay UDP unavailable", 503)
			return
		}
		ctx, cancel := context.WithCancel(context.WithoutCancel(r.Context()))
		session = &sharedRelaySession{owner: r.Header.Get("X-Trim-Userid"), udp: udp, ctx: ctx, cancel: cancel, members: map[*sharedRelayMember]bool{}, done: make(chan struct{}), port: port, cleanup: func() {}}
		if h.anonymous {
			service, ok := h.network.(*Service)
			if !ok {
				udp.Close()
				cancel()
				http.Error(w, "relay unavailable", 503)
				return
			}
			policy, cleanup, err := service.registerCloudflareRelay(ctx, uint16(udp.LocalAddr().(*net.UDPAddr).Port))
			if err != nil {
				udp.Close()
				cancel()
				http.Error(w, "relay policy unavailable", 503)
				return
			}
			session.ctx = policy
			session.cleanup = cleanup
			service.setCloudflareQueuePressure(uint16(udp.LocalAddr().(*net.UDPAddr).Port), func() bool {
				session.mu.Lock()
				defer session.mu.Unlock()
				for m := range session.members {
					if len(m.queue) >= 12 {
						return true
					}
				}
				return false
			})
		}
		go h.sharedUDP(session)
	}
	session.mu.Lock()
	if session.ctx.Err() != nil || len(session.members) >= 2 {
		session.mu.Unlock()
		http.Error(w, "relay session unavailable", 409)
		if ticket == "" {
			h.closeShared(session)
		}
		return
	}
	// Reserve the member before upgrade so the previous socket cannot destroy a
	// session while its successor is establishing TLS/WebSocket.
	prior := []*sharedRelayMember{}
	for m := range session.members {
		prior = append(prior, m)
	}
	member := &sharedRelayMember{queue: make(chan []byte, 16)}
	session.members[member] = true
	session.mu.Unlock()
	defer func() {
		session.mu.Lock()
		delete(session.members, member)
		empty := len(session.members) == 0
		session.mu.Unlock()
		if empty {
			h.closeShared(session)
		}
	}()
	w.Header().Set("X-FnCPN-Relay-Mode", "shared")
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{CompressionMode: websocket.CompressionDisabled, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxRelayDatagramSize)
	ctx, cancel := context.WithCancel(session.ctx)
	defer cancel()
	session.mu.Lock()
	member.conn = conn
	member.cancel = cancel
	session.mu.Unlock()
	if len(prior) > 0 {
		timer := time.AfterFunc(5*time.Second, func() {
			if ctx.Err() != nil {
				return
			}
			for _, old := range prior {
				session.mu.Lock()
				c := old.conn
				session.mu.Unlock()
				if c != nil {
					c.CloseNow()
				}
			}
		})
		defer timer.Stop()
	}
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-ctx.Done():
				return
			case data := <-member.queue:
				write, stop := context.WithTimeout(ctx, 5*time.Second)
				err := conn.Write(write, websocket.MessageBinary, data)
				stop()
				if err != nil {
					cancel()
					conn.CloseNow()
					return
				}
			}
		}
	}()
	defer func() { cancel(); conn.CloseNow(); <-writerDone }()
	for {
		read, stop := context.WithTimeout(ctx, 90*time.Second)
		kind, data, err := conn.Read(read)
		stop()
		if err != nil {
			return
		}
		if kind == websocket.MessageText && string(data) == "ticket" {
			random := make([]byte, 32)
			if _, err = rand.Read(random); err != nil {
				return
			}
			token := base64.RawURLEncoding.EncodeToString(random)
			h.shared.mu.Lock()
			if h.shared.tickets == nil {
				h.shared.tickets = map[string]sharedRelayTicket{}
			}
			for k, v := range h.shared.tickets {
				if time.Now().After(v.expires) || v.session == session {
					delete(h.shared.tickets, k)
				}
			}
			if len(h.shared.tickets) >= maxRelayConnections {
				h.shared.mu.Unlock()
				return
			}
			h.shared.tickets[token] = sharedRelayTicket{session, time.Now().Add(15 * time.Second)}
			h.shared.mu.Unlock()
			write, stop := context.WithTimeout(ctx, 5*time.Second)
			err = conn.Write(write, websocket.MessageText, []byte(token))
			stop()
			if err != nil {
				return
			}
			continue
		}
		if kind != websocket.MessageBinary || len(data) == 0 || len(data) > maxRelayDatagramSize {
			return
		}
		if _, err = session.udp.Write(data); err != nil {
			return
		}
	}
}
func (h *relayHandler) closeShared(s *sharedRelaySession) {
	s.cancel()
	s.udp.Close()
	<-s.done
	h.shared.mu.Lock()
	for token, v := range h.shared.tickets {
		if v.session == s {
			delete(h.shared.tickets, token)
		}
	}
	h.shared.mu.Unlock()
}
func (h *relayHandler) sharedUDP(s *sharedRelaySession) {
	defer close(s.done)
	defer s.cancel()
	defer s.cleanup()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for m := range s.members {
			if m.cancel != nil {
				m.cancel()
			}
			if m.conn != nil {
				m.conn.CloseNow()
			}
		}
	}()
	wake := context.AfterFunc(s.ctx, func() { s.udp.Close() })
	defer wake()
	buffer := make([]byte, maxRelayDatagramSize)
	for {
		n, err := s.udp.Read(buffer)
		if err != nil {
			return
		}
		if n == 0 {
			continue
		}
		if h.anonymous && n >= 4 && binary.LittleEndian.Uint32(buffer[:4]) == 2 {
			service, ok := h.network.(*Service)
			if !ok {
				return
			}
			if _, err = service.applyCloudflarePolicy(context.WithValue(s.ctx, policyForceKey{}, true), service.cfRuntimeSettings(), false); err != nil {
				return
			}
		}
		data := append([]byte(nil), buffer[:n]...)
		s.mu.Lock()
		for m := range s.members {
			select {
			case m.queue <- data:
			default: /* IP datagrams are allowed to drop; a slow old WSS must not block its successor. */
			}
		}
		s.mu.Unlock()
	}
}
