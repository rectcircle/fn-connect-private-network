package client

import "testing"

func TestDHCPDataRestrictedHint(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want bool
	}{
		{"absent", nil, false},
		{"plain", []byte("ANDROID_METERED"), true},
		{"binary", []byte("\x00\xffANDROID_METERED\x00\x80"), true},
		{"openharmony", []byte("OPEN_HARMONY"), true},
		{"openharmony binary", []byte("\x00OPEN_HARMONY\x00"), true},
		{"openharmony truncated", []byte("OPEN_HARMON"), false},
		{"other vendor", []byte("HGW-CT"), false},
		{"truncated", []byte("ANDROID_METERE"), false},
		{"different case", []byte("android_metered"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dhcpDataRestrictedHint(tc.data); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
	// A network change must not retain an affirmative result from an old lease.
	if !dhcpDataRestrictedHint([]byte("ANDROID_METERED")) || dhcpDataRestrictedHint(nil) {
		t.Fatal("metered hint survived removal of the DHCP option")
	}
}

func TestDHCPDataRestrictedPacketReadsOnlyVendorHex(t *testing.T) {
	packet := []byte("options:\nvendor_specific (opaque): \n0000  41 4e 44 52 4f 49 44 5f  4d 45 54 45 52 45 44     ANDROID_METERED \n\nend (none): \n")
	if !dhcpDataRestrictedPacket(packet) {
		t.Fatal("current Android hotspot ACK not recognized")
	}
	for _, p := range []string{
		"host_name (string): ANDROID_METERED\n",
		"option_125 (opaque):\n0000 41 4e 44 52 4f 49 44 5f 4d 45 54 45 52 45 44 ANDROID_METERED\n",
		"vendor_specific (opaque):\n0000 00 01 ANDROID_METERED\n",
		"vendor_specific (opaque):\n0000 41 4e 44\nhost_name (string): ANDROID_METERED\n",
	} {
		if dhcpDataRestrictedPacket([]byte(p)) {
			t.Fatalf("false positive: %q", p)
		}
	}
}

func TestDHCPDataRestrictedOpenHarmonyLease(t *testing.T) {
	packet := []byte("vendor_specific (opaque):\n0000  4f 50 45 4e 5f 48 41 52 4d 4f 4e 59  OPEN_HARMONY\nend (none):\n")
	if !dhcpDataRestrictedPacket(packet) {
		t.Fatal("OpenHarmony option 43 must be treated as metered")
	}
	for _, packet := range []string{
		"host_name (string): OPEN_HARMONY\n",
		"option_125 (opaque):\n0000 4f 50 45 4e 5f 48 41 52 4d 4f 4e 59 OPEN_HARMONY\n",
		"vendor_specific (opaque):\n0000 00 01 OPEN_HARMONY\n",
		"vendor_specific (opaque):\n0000 48 47 57 HGW\nend (none):\n",
	} {
		if dhcpDataRestrictedPacket([]byte(packet)) {
			t.Fatalf("non-OpenHarmony lease recognized: %q", packet)
		}
	}
}
