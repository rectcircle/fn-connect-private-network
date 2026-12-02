package model

import (
	"net/http"
	"testing"
)

func TestSpeedTestResponseProofBindsNASRequestAndFreshNonce(t *testing.T) {
	key := []byte("01234567890123456789012345678901")
	request := http.Header{}
	request.Set("X-FnCPN-Device", "device")
	request.Set("X-FnCPN-Time", "123")
	request.Set("X-FnCPN-Test-Nonce", NewSpeedTestNonce())
	response := http.Header{}
	response.Set("X-FnCPN-Test-Proof", SpeedTestResponseProof(key, "device", "GET", SpeedTestPath+"/download", 123, request.Get("X-FnCPN-Test-Nonce")))
	if err := VerifySpeedTestResponse(key, request, response, "GET", SpeedTestPath+"/download"); err != nil {
		t.Fatal(err)
	}
	originalNonce := request.Get("X-FnCPN-Test-Nonce")
	request.Set("X-FnCPN-Test-Nonce", NewSpeedTestNonce())
	if VerifySpeedTestResponse(key, request, response, "GET", SpeedTestPath+"/download") == nil {
		t.Fatal("replayed NAS response accepted")
	}
	request.Set("X-FnCPN-Test-Nonce", originalNonce)
	if VerifySpeedTestResponse([]byte("another-nas-key"), request, response, "GET", SpeedTestPath+"/download") == nil {
		t.Fatal("another NAS accepted")
	}
}
