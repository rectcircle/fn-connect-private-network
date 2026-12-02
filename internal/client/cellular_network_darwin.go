//go:build darwin && cgo && !ios

package client

/*
#cgo CFLAGS: -fblocks -std=gnu11
#cgo LDFLAGS: -framework Network -framework Foundation -framework SystemConfiguration
#include <Network/Network.h>
#include <SystemConfiguration/SystemConfiguration.h>
#include <SystemConfiguration/SCDynamicStoreCopyDHCPInfo.h>
#include <dispatch/dispatch.h>
#include <pthread.h>
#include <stdatomic.h>
static pthread_once_t cellular_once = PTHREAD_ONCE_INIT;
static _Atomic int cellular_flags = -1;
static nw_path_monitor_t cellular_monitor;
static dispatch_semaphore_t cellular_ready;
static void cellular_start(void) {
 cellular_ready = dispatch_semaphore_create(0);
 cellular_monitor = nw_path_monitor_create();
 nw_path_monitor_set_queue(cellular_monitor,dispatch_queue_create("cn.rectcircle.fncpn.network-cost",DISPATCH_QUEUE_SERIAL));
 nw_path_monitor_set_update_handler(cellular_monitor, ^(nw_path_t path) {
  int restricted = nw_path_is_expensive(path) || nw_path_is_constrained(path) || nw_path_uses_interface_type(path,nw_interface_type_cellular);
  atomic_store(&cellular_flags,restricted);
  dispatch_semaphore_signal(cellular_ready);
 });
 nw_path_monitor_start(cellular_monitor);
}
// Read the current primary service on every check: never cache a previous
// hotspot lease across network changes. This is local configd IPC, not DHCP traffic.
static CFDataRef cellular_vendor_option(void) {
 CFDictionaryRef info = SCDynamicStoreCopyDHCPInfo(NULL, NULL);
 if (info == NULL) return NULL;
 CFDataRef option = DHCPInfoGetOptionData(info, 43);
 if (option != NULL) CFRetain(option);
 CFRelease(info);
 return option;
}
static int cellular_current(void) {
 pthread_once(&cellular_once,cellular_start);
 if(atomic_load(&cellular_flags)<0)dispatch_semaphore_wait(cellular_ready,dispatch_time(DISPATCH_TIME_NOW,NSEC_PER_SEC));
 return atomic_load(&cellular_flags);
}
*/
import "C"

import (
	"context"
	"os/exec"
	"time"
	"unsafe"
)

// Passive system path monitoring; no DNS, speed probe or application window.
// Until the first system event arrives, avoid automatic bulk transfers.
func systemCellularNetwork() bool {
	if C.cellular_current() != 0 {
		return true
	}
	option := C.cellular_vendor_option()
	if option != 0 {
		defer C.CFRelease(C.CFTypeRef(option))
		if dhcpDataRestrictedHint(C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(option)), C.int(C.CFDataGetLength(option)))) {
			return true
		}
	}
	// configd's legacy DHCPInfo API can omit option 43 even when ipconfig's
	// locally stored ACK contains it. Read that lease on the physical interface,
	// never the tunnel interface. No DHCP renewal or network probe is performed.
	iface, err := defaultPhysicalInterface()
	if err != nil || iface == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	packet, err := exec.CommandContext(ctx, "/usr/sbin/ipconfig", "getpacket", iface).Output()
	return err == nil && dhcpDataRestrictedPacket(packet)
}
