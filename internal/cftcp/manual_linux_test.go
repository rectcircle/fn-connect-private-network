package cftcp

import "testing"

func TestPressureDeadlineUsesSampleTime(t *testing.T) {
	const sampleTime = uint64(10_000_000_000)
	const expires = sampleTime + uint64(pressureLifetime)
	high := pressureSample{High: true, At: sampleTime}
	if got := high.deadline(expires - 1); got != expires {
		t.Fatalf("got deadline %d, want %d", got, expires)
	}
	if high.deadline(expires) != 0 || high.deadline(sampleTime-1) != 0 ||
		(pressureSample{At: sampleTime}).deadline(sampleTime) != 0 {
		t.Fatal("expired, future or clear sample asserted pressure")
	}
}
