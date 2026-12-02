//go:build !windows

package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"github.com/rectcircle/fn-connect-private-network/internal/version"
)

func TestNASMeasurementAdapterUsesExistingAuthenticatedFiniteEndpoints(t *testing.T) {
	api, _ := speedFixture(t)
	var nonces sync.Map
	handler := api.cloudflareRelayHandler()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nonce := r.Header.Get("X-FnCPN-Test-Nonce")
		if nonce == "" {
			t.Error("missing nonce")
		}
		if _, loaded := nonces.LoadOrStore(nonce, true); loaded {
			t.Error("reused nonce")
		}
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	request := nasMeasurementRequest(server.Client(), server.URL, "__nas__", api.nasSpeedKey())
	response, err := request(t.Context(), "GET", model.SpeedTestPath+"/download?bytes=1024", nil)
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if err != nil || n != 1024 {
		t.Fatalf("download %d %v", n, err)
	}
	var group sync.WaitGroup
	for i := 0; i < 2; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			response, err := request(t.Context(), "POST", model.SpeedTestPath+"/upload?chunkBytes=1048576", bytes.NewReader(make([]byte, 1<<20)))
			if err != nil {
				t.Error(err)
				return
			}
			defer response.Body.Close()
			var receipt model.SpeedTestStats
			if err := json.NewDecoder(response.Body).Decode(&receipt); err != nil || receipt.Bytes != 1<<20 || receipt.TotalBytes != 1<<20 {
				t.Errorf("receipt %+v %v", receipt, err)
			}
		}()
	}
	group.Wait()
}

func TestNASMeasurementAdapterRejectsMissingResponseProof(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-FnCPN-Version", version.Current)
		w.WriteHeader(200)
	}))
	defer server.Close()
	request := nasMeasurementRequest(server.Client(), server.URL, "__nas__", make([]byte, 32))
	if _, err := request(t.Context(), "GET", model.SpeedTestPath+"/download?bytes=1024", nil); err == nil {
		t.Fatal("missing proof accepted")
	}
	// Supplying no key must not silently fall back to unauthenticated measurement.
	if out := measureNASDownload(t.Context(), server.Client(), server.URL, nil, "", nil); out.Complete || out.Error == "" {
		t.Fatal(out)
	}
}
