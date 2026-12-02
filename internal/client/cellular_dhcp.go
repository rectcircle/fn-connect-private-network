package client

import (
	"bytes"
	"strconv"
	"strings"
)

// DHCP option 43 identifies Android metered tethering and OpenHarmony devices.
// OpenHarmony is conservatively treated as metered even without an upstream
// billing signal, to avoid unintended bulk traffic. The marker may
// occur anywhere in the binary vendor data, with or without a terminating NUL.
// Absence is not proof of an unmetered network; system flags still take priority.
func dhcpDataRestrictedHint(vendorOption []byte) bool {
	return bytes.Contains(vendorOption, []byte("ANDROID_METERED")) ||
		bytes.Contains(vendorOption, []byte("OPEN_HARMONY"))
}

// ipconfig renders opaque option data as a hex dump. Inspect only option 43,
// not an arbitrary hostname, another option or the printable text column.
func dhcpDataRestrictedPacket(packet []byte) bool {
	var vendor []byte
	reading := false
	for _, line := range strings.Split(string(packet), "\n") {
		if strings.HasPrefix(line, "vendor_specific (opaque):") {
			reading = true
			continue
		}
		if !reading {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields[0]) != 4 {
			break
		}
		if _, err := strconv.ParseUint(fields[0], 16, 16); err != nil {
			break
		}
		for _, field := range fields[1:] {
			if len(field) != 2 {
				break
			}
			n, err := strconv.ParseUint(field, 16, 8)
			if err != nil {
				break
			}
			vendor = append(vendor, byte(n))
		}
	}
	return dhcpDataRestrictedHint(vendor)
}
