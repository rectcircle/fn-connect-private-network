//go:build linux

package linux

import (
	"os"
	"runtime"
	"testing"

	"github.com/vishvananda/netlink"
	"github.com/vishvananda/netns"
)

func TestServerPacingInIsolatedNamespace(t *testing.T) {
	if os.Getenv("FNCPN_KERNEL_TESTS") != "1" {
		t.Skip("opt-in root kernel test")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	old, err := netns.Get()
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	ns, err := netns.New()
	if err != nil {
		t.Fatal(err)
	}
	defer ns.Close()
	defer netns.Set(old)
	link := &netlink.GenericLink{LinkAttrs: netlink.LinkAttrs{Name: "fq-test"}, LinkType: "wireguard"}
	if err = netlink.LinkAdd(link); err != nil {
		t.Fatal(err)
	}
	linkFound, err := netlink.LinkByName("fq-test")
	if err != nil {
		t.Fatal(err)
	}
	if err = ensureServerPacing(linkFound); err != nil {
		t.Fatal(err)
	}
	if err = ensureServerPacing(linkFound); err != nil {
		t.Fatal("reapply", err)
	}
	queues, err := netlink.QdiscList(linkFound)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range queues {
		if fq, ok := q.(*netlink.Fq); ok {
			if fq.Pacing != 1 || (fq.FlowMaxRate != 0 && fq.FlowMaxRate != ^uint32(0)) || fq.FlowPacketLimit != 1024 {
				t.Fatalf("unexpected pacing: %+v", fq)
			}
			return
		}
	}
	t.Fatal("fq not installed")
}
