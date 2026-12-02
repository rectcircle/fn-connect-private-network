package cloudflare

import "testing"

func pair(ip string, rate float64) []Sample {
	return []Sample{{IP: ip, Mbps: rate, Complete: true}, {IP: ip, Mbps: rate, Complete: true}}
}
func TestDuplexUsesRawEightyTwentyAndRequiresBoth(t *testing.T) {
	down := append(pair("A", 22), pair("B", 20)...)
	up := append(pair("A", 0.23), pair("B", 2)...)
	if got, err := SelectDuplexSingle(down, up, ""); err != nil || got != "A" {
		t.Fatal(got, err)
	}
	down = append(down, pair("C", 21)...)
	up = append(up, pair("C", 5)...)
	if got, err := SelectDuplexSingle(down, up, "A"); err != nil || got != "C" {
		t.Fatal("old 5% retention must not apply", got, err)
	}
	if _, err := SelectDuplexSingle(down, nil, ""); err == nil {
		t.Fatal("missing uploads accepted")
	}
	partial := pair("A", 1)
	partial[1].Complete = false
	if _, err := SelectDuplexSingle(pair("A", 22), partial, ""); err == nil {
		t.Fatal("partial upload accepted")
	}
}
func TestDuplexExactTiePrefersCurrentAndUsesMean(t *testing.T) {
	down := append(pair("A", 20), pair("B", 20)...)
	up := append(pair("A", 2), pair("B", 2)...)
	if got, _ := SelectDuplexSingle(down, up, "B"); got != "B" {
		t.Fatal(got)
	}
	down[0].Mbps = 10
	down[1].Mbps = 32
	if got, _ := SelectDuplexSingle(down, up, "B"); got != "A" {
		t.Fatal("mean not peak, no retention threshold", got)
	}
	// Unrelated candidates cannot change the ordering of A and B.
	down = append(down, pair("slow", 0.1)...)
	up = append(up, pair("slow", 0.1)...)
	if got, _ := SelectDuplexSingle(down, up, ""); got != "A" {
		t.Fatal(got)
	}
}

func TestSingleRoundDuplexRequiresBothDirections(t *testing.T) {
	down := []Sample{{IP: "A", Mbps: 20, Complete: true}, {IP: "B", Mbps: 19, Complete: true}}
	up := []Sample{{IP: "A", Mbps: 1, Complete: true}, {IP: "B", Mbps: 10, Complete: true}}
	if got, err := SelectDuplexSingle(down, up, "A"); err != nil || got != "B" {
		t.Fatal(got, err)
	}
	up[1].Complete = false
	if got, err := SelectDuplexSingle(down, up, "B"); err != nil || got != "A" {
		t.Fatal(got, err)
	}
	if _, err := SelectDuplexSingle(down, nil, ""); err == nil {
		t.Fatal("missing upload accepted")
	}
}
