package cloudflare

import "testing"

func TestTargetViewKeepsSuccessfulDownloadWhenUploadFails(t *testing.T) {
	r := TargetRow(MeasurementRow{ID: "ip"}, []Sample{{Mbps: 25, Bytes: 1024, ElapsedMS: 10000, Complete: true}}, []Sample{{Error: `Post "https://secret.test/upload?id=credential": context deadline exceeded`}}, 1, false, true, "", 0, 0, 10000)
	if r.Download == nil || *r.Download != 25 || r.Upload != nil || r.Eligible || r.State != "failed" || r.Detail == "" {
		t.Fatal(r)
	}
	if Diagnostic(`https://secret.test/?key=password`) != "[地址]" {
		t.Fatal("diagnostic credential leak")
	}
}
func TestAddressEditorHandlesNonOctetAndNonHextetPrefixes(t *testing.T) {
	cases := []struct {
		in  AddressDraft
		ip  string
		bad bool
	}{
		{AddressDraft{Family: "4", Prefix: "104.16.0.0/13", Suffix: "23.255.255"}, "104.23.255.255", false},
		{AddressDraft{Family: "4", Prefix: "104.16.0.0/13", Suffix: "24.0.1"}, "", true},
		{AddressDraft{Family: "4", Suffix: "2606:4700::1234"}, "2606:4700::1234", false},
		{AddressDraft{Family: "6", Prefix: "2a06:98c0::/29", Suffix: "98c7:0:0:0:0:0:1"}, "2a06:98c7::1", false},
		{AddressDraft{Family: "6", Prefix: "2a06:98c0::/29", Suffix: "98c8:0:0:0:0:0:1"}, "", true},
		{AddressDraft{Family: "6", Prefix: "2606:4700::/32", Suffix: "::1"}, "2606:4700::1", false},
		{AddressDraft{Family: "4", IP: "192.168.1.1"}, "", true},
	}
	for _, c := range cases {
		got := EditAddress(c.in)
		if (got.Error != "") != c.bad || !c.bad && got.IP != c.ip {
			t.Fatalf("%+v => %+v", c.in, got)
		}
	}
}
