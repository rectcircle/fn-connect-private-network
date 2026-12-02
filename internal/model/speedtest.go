package model

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

const SpeedTestPath = "/api/v1/speedtest"
const SpeedTestDurationMS = 8000
const SpeedTestMaxBytes int64 = 512 << 20

// The proof authorizes one HTTP request, not a server-side test session.
func SpeedTestProof(key []byte, device, method, path string, timestamp int64) string {
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "fncpn-speedtest-v2\n%s\n%s\n%s\n%d", device, method, path, timestamp)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

type SpeedTestStats struct {
	Bytes      int64 `json:"receivedBytes"`
	ElapsedMS  int64 `json:"elapsedMs"`
	TotalBytes int64 `json:"totalBytes"`
}

// Response proofs identify the NAS on a CF path without trusting an HTTP status
// or version header alone. The nonce makes each measurement response distinct.
func SpeedTestResponseProof(key []byte, device, method, path string, timestamp int64, nonce string) string {
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "fncpn-speedtest-response-v1\n%s\n%s\n%s\n%d\n%s", device, method, path, timestamp, nonce)
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func NewSpeedTestNonce() string {
	var value [32]byte
	_, _ = rand.Read(value[:])
	return base64.RawURLEncoding.EncodeToString(value[:])
}
func VerifySpeedTestResponse(key []byte, request, response http.Header, method, path string) error {
	nonce := request.Get("X-FnCPN-Test-Nonce")
	decoded, err := base64.RawURLEncoding.DecodeString(nonce)
	if err != nil || len(decoded) != 32 {
		return errors.New("invalid measurement response nonce")
	}
	timestamp, err := strconv.ParseInt(request.Get("X-FnCPN-Time"), 10, 64)
	if err != nil {
		return err
	}
	expected := SpeedTestResponseProof(key, request.Get("X-FnCPN-Device"), method, path, timestamp, nonce)
	if !hmac.Equal([]byte(expected), []byte(response.Get("X-FnCPN-Test-Proof"))) {
		return errors.New("NAS measurement response identity verification failed")
	}
	return nil
}
