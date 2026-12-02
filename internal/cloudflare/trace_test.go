package cloudflare

import (
	"strings"
	"testing"
)

func TestTraceRetainsOnlyValidColo(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"ip=203.0.113.1\ncolo=LAX\nloc=CN\n", "LAX"},
		{"colo=LAX\r\n", "LAX"},
		{"colo=<script>\n", ""},
		{"colo=unknown\n", ""},
		{"loc=CN\n", ""},
		{strings.Repeat("x", 8193) + "\ncolo=LAX", ""},
	} {
		if got := parseTraceArea([]byte(tc.body)).Colo; got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestEntryCandidateBudgetIncludesBothFamilies(t *testing.T) {
	ips := []string{"104.16.1.1", "104.16.1.2", "104.16.1.3", "104.16.1.4", "2606:4700::1", "2606:4700::2"}
	for _, current := range []string{"", "104.16.1.4", "2606:4700::2"} {
		got := CandidateSubset(ips, current, 4)
		v4, v6 := false, false
		for _, ip := range got {
			if strings.Contains(ip, ":") {
				v6 = true
			} else {
				v4 = true
			}
		}
		if len(got) != 4 || !v4 || !v6 {
			t.Fatal("one address family exhausted the budget", current, got)
		}
	}
}

func TestTraceAreaKeepsOnlyValidatedLocation(t *testing.T) {
	got := parseTraceArea([]byte("ip=203.0.113.1\nloc=CN\ncolo=HKG\nloc=XX\n"))
	if got != (Area{Colo: "HKG", Country: "CN"}) {
		t.Fatal(got)
	}
	if got := parseTraceArea([]byte("loc=<payload>\ncolo=missing\n")); got != (Area{}) {
		t.Fatal(got)
	}
}
