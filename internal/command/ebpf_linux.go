//go:build linux && !android && !harmonyos

package command

import (
	"errors"
	"os"

	"github.com/rectcircle/fn-connect-private-network/internal/cftcp"
	"github.com/vishvananda/netlink"
)

func runServerEBPF(args []string) error {
	if os.Geteuid() != 0 {
		return errors.New("optional eBPF operations require sudo")
	}
	if len(args) == 1 {
		switch args[0] {
		case "pressure":
			return cftcp.SyncPressure()
		case "unload":
			routes, err := netlink.RouteListFiltered(netlink.FAMILY_V4, &netlink.Route{Protocol: 196}, netlink.RT_FILTER_PROTOCOL)
			if err != nil {
				return err
			}
			for _, route := range routes {
				if route.Congctl == "fncpn_cf" {
					return errors.New("withdraw FnCPN TCP routes before unloading")
				}
			}
			return cftcp.UnloadManual()
		}
	}
	if len(args) == 2 && (args[0] == "load" || args[0] == "apply") {
		settings, err := cftcp.ReadManualSettings(args[1])
		if err != nil {
			return err
		}
		if args[0] == "load" {
			return cftcp.LoadManual(settings)
		}
		return cftcp.ApplyManual(settings)
	}
	return errors.New("usage: fncpn server ebpf {load STATE|apply STATE|pressure|unload}")
}
