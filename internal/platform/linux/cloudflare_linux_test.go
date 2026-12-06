//go:build linux

package linux

import (
	"context"
	"net"
	"os"
	"runtime"
	"strconv"
	"testing"

	"github.com/rectcircle/fn-connect-private-network/internal/cftcp"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
	"golang.org/x/sys/unix"
	"golang.zx2c4.com/wireguard/wgctrl"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

// Isolated network namespace: never changes installed WG, host routes or NAS sockets.
func TestCloudflarePolicyScopesAndRemovesOwnedRoutes(t *testing.T) {
	if os.Getenv("FNCPN_TEST_BPF") != "1" {
		t.Skip("requires opt-in privileged Linux namespace test")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	original, err := netns.Get()
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	name := "fncpn-cf-test-" + strconv.Itoa(os.Getpid())
	ns, err := netns.NewNamed(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = netns.Set(original); _ = ns.Close(); _ = netns.DeleteNamed(name) }()
	loop, err := netlink.LinkByName("lo")
	if err != nil {
		t.Fatal(err)
	}
	if err = netlink.LinkSetUp(loop); err != nil {
		t.Fatal(err)
	}
	link := &netlink.GenericLink{LinkAttrs: netlink.LinkAttrs{Name: "fncpncf0", Alias: "fncpn:test"}, LinkType: "wireguard"}
	if err = netlink.LinkAdd(link); err != nil {
		t.Fatal(err)
	}
	defer netlink.LinkDel(link)
	if err = netlink.LinkSetAlias(link, "fncpn:test"); err != nil {
		t.Fatal(err)
	}
	if err = netlink.LinkSetUp(link); err != nil {
		t.Fatal(err)
	}
	key, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	peerKey, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	client, err := wgctrl.New()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	_, allowed, _ := net.ParseCIDR("192.0.2.2/32")
	if err = client.ConfigureDevice(link.Name, wgtypes.Config{PrivateKey: &key, Peers: []wgtypes.PeerConfig{{PublicKey: peerKey.PublicKey(), AllowedIPs: []net.IPNet{*allowed}, Endpoint: &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 54321}}}}); err != nil {
		t.Fatal(err)
	}
	controller := &cftcp.Controller{}
	defer controller.Close()
	if err := controller.Configure(model.CloudflareTCPSettings{Algorithm: "fncpn"}); err != nil {
		t.Fatal(err)
	}
	engine := &ServerEngine{interfaceName: link.Name, ownerToken: "test", active: true}
	defer engine.closeCloudflareLocked()
	p := model.CloudflarePolicy{TCP: (model.CloudflareTCPSettings{Algorithm: "fncpn"}).WithDefaults(), RelayPorts: []uint16{54321}}
	applied := func() (model.CloudflareTCPSettings, error) { return p.TCP, nil }
	publish := func(bool) error { return nil }
	if _, err = engine.applyCloudflarePolicy(context.Background(), p, applied, publish); err != nil {
		t.Fatal(err)
	}
	routes, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Protocol: cfRouteProtocol}, netlink.RT_FILTER_PROTOCOL)
	if err != nil || len(routes) != 1 || routes[0].Congctl != "fncpn_cf" || routes[0].Dst.String() != allowed.String() {
		t.Fatal("wrong scope", routes, err)
	}
	p.RelayPorts = nil
	if _, err = engine.applyCloudflarePolicy(context.Background(), p, applied, publish); err != nil {
		t.Fatal(err)
	}
	routes, err = netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Protocol: cfRouteProtocol}, netlink.RT_FILTER_PROTOCOL)
	if err != nil || len(routes) != 0 {
		t.Fatal("CF route policy leaked after leaving CF", routes, err)
	}
	p.TCP.Algorithm = "system"
	if _, err = engine.applyCloudflarePolicy(context.Background(), p, applied, publish); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_TCP)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	alg, err := unix.GetsockoptString(fd, unix.IPPROTO_TCP, unix.TCP_CONGESTION)
	if err != nil || alg == "fncpn_cf" {
		t.Fatal("system default was modified", alg, err)
	}
}
