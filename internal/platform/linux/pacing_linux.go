//go:build linux

package linux

import (
	"fmt"
	"github.com/vishvananda/netlink"
)

// Called only after server interface ownership has been verified. Avoid
// replacing an existing fq on each peer/config refresh (which flushes queues).
func ensureServerPacing(link netlink.Link) error {
	queues, err := netlink.QdiscList(link)
	if err != nil {
		return err
	}
	for _, q := range queues {
		if q.Attrs().Parent == netlink.HANDLE_ROOT && q.Type() == "fq" {
			return nil
		}
	}
	q := netlink.NewFq(netlink.QdiscAttrs{LinkIndex: link.Attrs().Index, Handle: netlink.MakeHandle(1, 0), Parent: netlink.HANDLE_ROOT})
	q.PacketLimit = 4096
	q.FlowPacketLimit = 1024
	// No fixed rate cap: honor TCP's own pacing, including faster direct links.
	if err := netlink.QdiscReplace(q); err != nil {
		return fmt.Errorf("configure WireGuard fq pacing: %w", err)
	}
	return nil
}
