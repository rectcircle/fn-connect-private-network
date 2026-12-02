//go:build !windows

package server

import (
	"bytes"
	"encoding/json"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"io"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func uploadCall(t *testing.T, api *PrivateAPIService, d model.Device, query string, body io.Reader, length int64) (int, model.UploadMeasurement) {
	t.Helper()
	r := httptest.NewRequest("POST", model.SpeedTestPath+"/upload?"+query, body)
	if length >= 0 {
		r.ContentLength = length
	}
	authorizeSpeed(r, api, d)
	r.Header.Set("X-FnCPN-Test-Nonce", model.NewSpeedTestNonce())
	r.RemoteAddr = netip.MustParsePrefix(d.OverlayAddress).Addr().String() + ":12345"
	w := httptest.NewRecorder()
	api.serveSpeedTest(w, r)
	var state model.UploadMeasurement
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, state
}
func lookupUpload(api *PrivateAPIService, id string) *uploadMeasurement {
	api.uploadMu.Lock()
	defer api.uploadMu.Unlock()
	return api.uploads[id]
}
func uploadCount(api *PrivateAPIService) int {
	api.uploadMu.Lock()
	defer api.uploadMu.Unlock()
	return len(api.uploads)
}
func TestUploadSessionPartialAccountingFreezeOwnershipAndCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, d := speedFixture(t)
		code, state := uploadCall(t, api, d, "uploadSession=create", nil, 0)
		if code != 200 || state.ID == "" {
			t.Fatal(code, state)
		}
		id := state.ID
		m := lookupUpload(api, id)
		if !m.add(100) {
			t.Fatal("first bytes rejected")
		}
		time.Sleep(9 * time.Second)
		m.add(200)
		if s := m.snapshot(); s.Complete || s.Bytes != 300 || s.ElapsedMS != 9000 {
			t.Fatal(s)
		}
		time.Sleep(time.Second)
		if m.add(500) {
			t.Fatal("late bytes accepted")
		}
		frozen := m.snapshot()
		if !frozen.Complete || frozen.ElapsedMS != 10000 || frozen.Bytes != 300 {
			t.Fatal(frozen)
		}
		time.Sleep(time.Second)
		if m.snapshot() != frozen {
			t.Fatal("frozen result changed")
		}
		other, _, err := createTestDevice(api.store, "Other Mac", testPublicKey(8))
		if err != nil {
			t.Fatal(err)
		}
		code, _ = uploadCall(t, api, other, "uploadSession=status&id="+id, nil, 0)
		if code != 404 {
			t.Fatal("cross-device session accessible", code)
		}
		code, _ = uploadCall(t, api, d, "uploadSession=close&id="+id, nil, 0)
		if code != 200 || uploadCount(api) != 0 {
			t.Fatal(code, uploadCount(api))
		}
		_, state = uploadCall(t, api, d, "uploadSession=create", nil, 0)
		time.Sleep(45 * time.Second)
		synctest.Wait()
		if uploadCount(api) != 0 {
			t.Fatal("session did not expire", state)
		}
	})
}
func TestUploadSessionBoundsAndIndependentAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, d := speedFixture(t)
		_, state := uploadCall(t, api, d, "uploadSession=create", nil, 0)
		code, _ := uploadCall(t, api, d, "uploadSession=data&id="+state.ID, bytes.NewReader([]byte("short")), 5)
		if code != 400 {
			t.Fatal("invalid block accepted", code)
		}
		uploadCall(t, api, d, "uploadSession=create", nil, 0)
		code, _ = uploadCall(t, api, d, "uploadSession=create", nil, 0)
		if code != 503 {
			t.Fatal("unbounded sessions", code)
		}
		other, _, err := createTestDevice(api.store, "Other Mac", testPublicKey(8))
		if err != nil {
			t.Fatal(err)
		}
		code, _ = uploadCall(t, api, other, "uploadSession=create", nil, 0)
		if code != 200 {
			t.Fatal("global exclusive session", code)
		}
		m := lookupUpload(api, state.ID)
		m.mu.Lock()
		m.state.Bytes = (8 << 30) - 10
		m.mu.Unlock()
		m.add(11)
		if s := m.snapshot(); s.Complete || s.Error == "" {
			t.Fatal("traffic cap not enforced", s)
		}
		time.Sleep(45 * time.Second)
		synctest.Wait()
	})
}

func TestUploadSessionsAreClosedWithService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, d := speedFixture(t)
		_, state := uploadCall(t, api, d, "uploadSession=create", nil, 0)
		measurement := lookupUpload(api, state.ID)
		api.Close()
		if uploadCount(api) != 0 || measurement.add(1) {
			t.Fatal("service close left upload active")
		}
		time.Sleep(45 * time.Second)
		synctest.Wait()
	})
}

type blockedUploadReader struct {
	first   bool
	stopped chan struct{}
	once    sync.Once
}

func (b *blockedUploadReader) Read(p []byte) (int, error) {
	if b.first {
		b.first = false
		return copy(p, make([]byte, 32<<10)), nil
	}
	<-b.stopped
	return 0, io.ErrClosedPipe
}
func (b *blockedUploadReader) Close() error { b.once.Do(func() { close(b.stopped) }); return nil }

type uploadDeadlineRecorder struct {
	*httptest.ResponseRecorder
	body *blockedUploadReader
}

func (w *uploadDeadlineRecorder) SetReadDeadline(deadline time.Time) error {
	if !deadline.After(time.Now()) {
		return w.body.Close()
	}
	return nil
}
func (w *uploadDeadlineRecorder) SetWriteDeadline(time.Time) error { return nil }
func TestUploadWindowAndCleanupInterruptBlockedLargePOSTs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api, d := speedFixture(t)
		for _, mode := range []string{"window", "window", "close", "expiry"} {
			_, state := uploadCall(t, api, d, "uploadSession=create", nil, 0)
			body := &blockedUploadReader{first: mode != "expiry", stopped: make(chan struct{})}
			r := httptest.NewRequest("POST", model.SpeedTestPath+"/upload?uploadSession=data&id="+state.ID, body)
			r.ContentLength = 8 << 20
			authorizeSpeed(r, api, d)
			r.RemoteAddr = netip.MustParsePrefix(d.OverlayAddress).Addr().String() + ":12345"
			w := &uploadDeadlineRecorder{ResponseRecorder: httptest.NewRecorder(), body: body}
			done := make(chan struct{})
			go func() { api.serveSpeedTest(w, r); close(done) }()
			synctest.Wait()
			switch mode {
			case "window":
				time.Sleep(10 * time.Second)
			case "close":
				uploadCall(t, api, d, "uploadSession=close&id="+state.ID, nil, 0)
			case "expiry":
				time.Sleep(45 * time.Second)
			}
			synctest.Wait()
			select {
			case <-done:
			default:
				t.Fatal("large POST read survived measurement", mode)
			}
			if mode == "window" {
				var final model.UploadMeasurement
				if err := json.Unmarshal(w.Body.Bytes(), &final); err != nil {
					t.Fatal(err, w.Body.String())
				}
				if !final.Complete || final.ElapsedMS != 10000 || final.Bytes != 32<<10 || w.Header().Get("Connection") != "close" {
					t.Fatal(final, w.Header())
				}
				uploadCall(t, api, d, "uploadSession=close&id="+state.ID, nil, 0)
			}
			if uploadCount(api) != 0 {
				t.Fatal("session remains after round", mode)
			}
		}
	})
}
