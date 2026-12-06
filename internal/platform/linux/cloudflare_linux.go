//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/cftcp"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/wgctrl"
)

const cfRouteProtocol = 196

// This state belongs to the privileged helper, never the unprivileged server.
// It only changes owned WG host routes whose authenticated endpoint is one of
// the server daemon's active loopback CF relay sockets.
type cloudflarePolicyState struct {
	mu           sync.Mutex
	pressureHigh bool
	pressureAt   time.Time
	settings     model.CloudflareTCPSettings
	routes       map[string]netlink.Route
}

func (e *ServerEngine) CloudflarePolicy(ctx context.Context, p model.CloudflarePolicy) (model.CloudflareTCPStatus, error) {
	return e.applyCloudflarePolicy(ctx, p, cftcp.AppliedSettings, cftcp.PublishPressure)
}

func (e *ServerEngine) applyCloudflarePolicy(ctx context.Context, p model.CloudflarePolicy, applied func() (model.CloudflareTCPSettings, error), publish func(bool) error) (model.CloudflareTCPStatus, error) {
	if err := ctx.Err(); err != nil {
		return model.CloudflareTCPStatus{}, err
	}
	if len(p.RelayPorts) > 256 {
		return model.CloudflareTCPStatus{}, errors.New("too many CF relay ports")
	}
	p.TCP = p.TCP.WithDefaults()
	if err := p.TCP.Validate(); err != nil {
		return model.CloudflareTCPStatus{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	status := model.CloudflareTCPStatus{Algorithm: p.TCP.Algorithm, WindowBytes: p.TCP.WindowBytes, PacingBPS: p.TCP.PacingBPS, State: "ready"}
	if p.TCP.Algorithm == "fncpn" {
		settings, err := applied()
		if err != nil {
			status.Algorithm = "system"
			status.Error = "专用算法未加载或需要重新加载。请在 NAS 上使用 sudo 运行 fncpn-ebpf enable。"
			p.TCP.Algorithm = "system"
		} else {
			status.WindowBytes, status.PacingBPS = settings.WindowBytes, settings.PacingBPS
			if settings.WindowBytes != p.TCP.WindowBytes || settings.PacingBPS != p.TCP.PacingBPS {
				status.Error = "已保存的 TCP 基线尚未应用。请在 NAS 上使用 sudo 运行 fncpn-ebpf apply。"
			}
			p.TCP = settings
		}
	}
	if !e.active {
		return status, errors.New("owned WireGuard network is inactive")
	}
	owned, err := netlink.LinkByName(e.interfaceName)
	if err != nil {
		return status, err
	}
	if owned.Type() != "wireguard" || owned.Attrs().Alias != "fncpn:"+e.ownerToken {
		return status, errors.New("WireGuard ownership mismatch")
	}
	if e.cfPolicy == nil {
		e.cfPolicy = &cloudflarePolicyState{routes: map[string]netlink.Route{}}
	}
	c := e.cfPolicy
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.settings != p.TCP {
		for key, r := range c.routes {
			if err = removeCFRoute(r); err != nil {
				return status, err
			}
			delete(c.routes, key)
		}
		c.settings = p.TCP
	}
	if p.Reset {
		for key, r := range c.routes {
			if err = destroyPeerTCP(r.Dst.IP); err != nil {
				return status, err
			}
			if err = netlink.RouteDel(&r); err != nil {
				return status, err
			}
			delete(c.routes, key)
		}
	}
	client, err := wgctrl.New()
	if err != nil {
		return status, err
	}
	defer client.Close()
	device, err := client.Device(e.interfaceName)
	if err != nil {
		return status, err
	}
	desired := map[string]netlink.Route{}
	if p.TCP.Algorithm == "fncpn" {
		for _, peer := range device.Peers {
			if peer.Endpoint == nil || !peer.Endpoint.IP.IsLoopback() || !slices.Contains(p.RelayPorts, uint16(peer.Endpoint.Port)) {
				continue
			}
			for _, ip := range peer.AllowedIPs {
				if ones, bits := ip.Mask.Size(); ones != 32 || bits != 32 {
					continue
				}
				desired[ip.String()] = netlink.Route{LinkIndex: owned.Attrs().Index, Dst: &net.IPNet{IP: append(net.IP(nil), ip.IP...), Mask: net.CIDRMask(32, 32)}, Table: unix.RT_TABLE_MAIN, Protocol: cfRouteProtocol, Scope: netlink.SCOPE_LINK, Congctl: "fncpn_cf"}
			}
		}
	}
	for key, r := range c.routes {
		if _, ok := desired[key]; !ok {
			if err = removeCFRoute(r); err != nil {
				return status, err
			}
			delete(c.routes, key)
		}
	}
	for key, r := range desired {
		if _, ok := c.routes[key]; ok {
			continue
		}
		existing, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Dst: r.Dst, Table: unix.RT_TABLE_MAIN}, netlink.RT_FILTER_DST|netlink.RT_FILTER_TABLE)
		if err != nil {
			return status, err
		}
		for _, old := range existing {
			if old.Dst != nil && old.Dst.String() == key && (old.Protocol != cfRouteProtocol || old.LinkIndex != r.LinkIndex) {
				return status, fmt.Errorf("refusing to replace unrelated host route %s", key)
			}
		}
		if err = destroyPeerTCP(r.Dst.IP); err != nil {
			return status, err
		}
		if err = netlink.RouteReplace(&r); err != nil {
			return status, err
		}
		c.routes[key] = r
	}
	high := p.TCP.Algorithm == "fncpn" && p.Pressure
	if (high || c.pressureHigh) && time.Since(c.pressureAt) >= time.Second {
		// Failure cannot interrupt the tunnel. The last kernel signal expires.
		if err := publish(high); err != nil {
			if e.logger != nil {
				e.logger.Warn("publish Cloudflare queue pressure", "error", err)
			}
		} else {
			c.pressureHigh = high
		}
		c.pressureAt = time.Now()
	}

	return status, nil
}
func removeCFRoute(r netlink.Route) error {
	if err := destroyPeerTCP(r.Dst.IP); err != nil {
		return err
	}
	return netlink.RouteDel(&r)
}
func destroyPeerTCP(ip net.IP) error {
	sockets, err := netlink.SocketDiagTCP(unix.AF_INET)
	if err != nil {
		return fmt.Errorf("enumerate CF business TCP: %w", err)
	}
	for _, s := range sockets {
		if !s.ID.Destination.Equal(ip) {
			continue
		}
		if s.State == 10 || s.State == 6 {
			continue
		}
		err = netlink.SocketDestroy(&net.TCPAddr{IP: s.ID.Source, Port: int(s.ID.SourcePort)}, &net.TCPAddr{IP: s.ID.Destination, Port: int(s.ID.DestinationPort)})
		if err != nil && !errors.Is(err, unix.ENOENT) {
			return fmt.Errorf("reset CF business TCP: %w", err)
		}
	}
	return nil
}
func (e *ServerEngine) closeCloudflareLocked() error {
	if e.cfPolicy == nil {
		return nil
	}
	c := e.cfPolicy
	for key, r := range c.routes {
		if err := removeCFRoute(r); err != nil {
			return err
		}
		delete(c.routes, key)
	}
	if c.pressureHigh {
		_ = cftcp.PublishPressure(false)
	}
	e.cfPolicy = nil
	return nil
}

func cleanupOwnedCFRoutes(link netlink.Link) error {
	routes, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{LinkIndex: link.Attrs().Index, Protocol: cfRouteProtocol}, netlink.RT_FILTER_OIF|netlink.RT_FILTER_PROTOCOL)
	if err != nil {
		return err
	}
	for _, r := range routes {
		if r.Congctl != "fncpn_cf" || r.Dst == nil {
			continue
		}
		if err = removeCFRoute(r); err != nil {
			return err
		}
	}
	return nil
}
