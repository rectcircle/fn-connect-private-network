package model

import "testing"

func TestCloudflareRelayAddressDoesNotAcceptArbitraryTargets(t *testing.T) {
	if err := ValidateCloudflareRelayURL("wss://test-nas.trycloudflare.com/relay/v1/wireguard"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"ws://test.trycloudflare.com/relay/v1/wireguard", "wss://test.trycloudflare.com.evil.test/relay/v1/wireguard", "wss://user@test.trycloudflare.com/relay/v1/wireguard", "wss://test.trycloudflare.com:443/relay/v1/wireguard", "wss://test.trycloudflare.com/admin", "wss://test.trycloudflare.com/relay/v1/wireguard?url=private", "wss://test.trycloudflare.com/relay/v1/wireguard#fragment"} {
		if ValidateCloudflareRelayURL(value) == nil {
			t.Fatal("accepted", value)
		}
	}
}

func TestCloudflareConnectionSettingsDefaultsAndValidation(t *testing.T) {
	defaults := (CloudflareSettings{Enabled: true}).WithDefaults()
	if defaults.Protocol != "http2" || defaults.IPVersion != "4" || !defaults.Enabled {
		t.Fatal(defaults)
	}
	for _, protocol := range []string{"auto", "http2", "quic"} {
		for _, ip := range []string{"auto", "4", "6"} {
			value := CloudflareSettings{Protocol: protocol, IPVersion: ip}
			if value.WithDefaults().Protocol != protocol || value.WithDefaults().IPVersion != ip || value.Validate() != nil {
				t.Fatal(value)
			}
		}
	}
	for _, value := range []CloudflareSettings{{Protocol: "tcp"}, {IPVersion: "ipv4"}} {
		if value.Validate() == nil {
			t.Fatal("accepted invalid setting", value)
		}
	}
}

func TestCloudflareManualBaselinesAreValidatedWithoutSilentDefaults(t *testing.T) {
	for _, s := range []CloudflareTCPSettings{{Source: "manual", WindowBytes: 0, PacingBPS: 5000000}, {Source: "manual", WindowBytes: 4 << 20, PacingBPS: 0}, {Source: "manual", WindowBytes: 64 << 20, PacingBPS: 5000000}, {Source: "manual", WindowBytes: 4 << 20, PacingBPS: 250000000}} {
		if s.Validate() == nil {
			t.Fatal("invalid manual baseline accepted", s)
		}
	}
	s := (CloudflareTCPSettings{Source: "manual", WindowBytes: 8 << 20, PacingBPS: 7500000}).WithDefaults()
	if !s.Customized || s.WindowBytes != 8<<20 || s.PacingBPS != 7500000 || s.Validate() != nil {
		t.Fatal(s)
	}
}
