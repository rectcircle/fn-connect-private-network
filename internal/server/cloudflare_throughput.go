package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

// Each request gets its own proof and nonce, including concurrent upload lanes.
// The shared engine never sees credentials or changes the pinned transport.
func nasMeasurementRequest(client *http.Client, origin, device string, key []byte) cf.RampRequest {
	return func(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
		parsed, err := url.ParseRequestURI(path)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, method, origin+path, body)
		if err != nil {
			return nil, err
		}
		req.Header = measurementHeaders(key, device, parsed.Path)
		stamp, _ := strconv.ParseInt(req.Header.Get("X-FnCPN-Time"), 10, 64)
		req.Header.Set("X-FnCPN-Proof", model.SpeedTestProof(key, device, method, parsed.Path, stamp))
		req.Header.Set("Accept-Encoding", "identity")
		req.Header.Set("Content-Type", "application/octet-stream")
		response, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		reject := func(err error) (*http.Response, error) { response.Body.Close(); return nil, err }
		if response.StatusCode != http.StatusOK {
			return reject(fmt.Errorf("NAS speed test HTTP %d", response.StatusCode))
		}
		if err := version.Check(version.Current, response.Header.Get("X-FnCPN-Version")); err != nil {
			return reject(err)
		}
		if err := model.VerifySpeedTestResponse(key, req.Header, response.Header, method, parsed.Path); err != nil {
			return reject(err)
		}
		return response, nil
	}
}

func measureNASDownload(ctx context.Context, client *http.Client, origin string, headers http.Header, ip string, progress func(cf.Sample) error, key ...[]byte) cf.Sample {
	if len(key) == 0 {
		return cf.Sample{IP: ip, Error: "NAS measurement key is required"}
	}
	return cf.WindowThroughput(ctx, nasMeasurementRequest(client, origin, headers.Get("X-FnCPN-Device"), key[0]), cf.NASRampTarget(model.SpeedTestPath), ip, false, 10*time.Second, progress)
}
func measureNASUpload(ctx context.Context, client *http.Client, origin string, headers http.Header, ip string, progress func(cf.Sample) error, key []byte) cf.Sample {
	return cf.WindowThroughput(ctx, nasMeasurementRequest(client, origin, headers.Get("X-FnCPN-Device"), key), cf.NASRampTarget(model.SpeedTestPath), ip, true, 10*time.Second, progress)
}
