package model

import "testing"

func TestCloudflareEdgeOverrideValidation(t *testing.T) {
	for _, ip := range []string{"", "198.41.200.63", "2606:4700:a0::1"} {
		s := CloudflareSettings{IPVersion: "auto", EdgeIP: ip}
		if err := s.Validate(); err != nil {
			t.Fatal(ip, err)
		}
	}
	for _, s := range []CloudflareSettings{
		{EdgeIP: "198.41.200.63:7844"}, {EdgeIP: "example.com"}, {EdgeIP: "127.0.0.1"}, {EdgeIP: "192.168.71.2"}, {EdgeIP: "0.0.0.0"}, {EdgeIP: "224.0.0.1"}, {EdgeIP: "::ffff:198.41.200.63"}, {EdgeIP: "2606:4700:a0::1", IPVersion: "4"}, {EdgeIP: "198.41.200.63", IPVersion: "6"},
	} {
		if s.Validate() == nil {
			t.Fatalf("accepted %+v", s)
		}
	}
}
