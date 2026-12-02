//go:build !windows

package server

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func TestTimedUploadRejectsEarlyEOFAndInvalidDuration(t *testing.T) {
	s, d := speedFixture(t)
	server := testSpeedServer(s, d)
	defer server.Close()
	for _, duration := range []string{"10000", "-1", "10001"} {
		req, _ := http.NewRequest("POST", server.URL+model.SpeedTestPath+"/upload?durationMs="+duration, strings.NewReader("short upload"))
		authorizeSpeed(req, s, d)
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if duration == "10000" {
			if strings.Contains(string(data), "event: complete") || !strings.Contains(string(data), "event: error") {
				t.Fatal(string(data))
			}
		} else if response.StatusCode != 400 {
			t.Fatal(duration, response.Status)
		}
	}
}

type earlyUploadBody struct{ read bool }

func (b *earlyUploadBody) Read(p []byte) (int, error) {
	if !b.read {
		b.read = true
		return copy(p, []byte("payload")), nil
	}
	time.Sleep(600 * time.Millisecond)
	return 0, io.EOF
}
func (*earlyUploadBody) Close() error { return nil }

type delayedUploadWriter struct{ *httptest.ResponseRecorder }

func (w delayedUploadWriter) Flush() { time.Sleep(time.Second); w.ResponseRecorder.Flush() }
func TestTimedUploadEarlyEOFStaysIncompleteWhenProgressFlushIsDelayed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, d := speedFixture(t)
		_ = d
		request := httptest.NewRequest("POST", "/", nil)
		request.Body = &earlyUploadBody{}
		writer := delayedUploadWriter{httptest.NewRecorder()}
		s.receiveTimedUploadFor(t.Context(), writer, request, http.NewResponseController(writer), time.Second, 8<<30)
		if strings.Contains(writer.Body.String(), "event: complete") || !strings.Contains(writer.Body.String(), "event: error") {
			t.Fatal(writer.Body.String())
		}
	})
}

func TestTimedUploadByteLimitIsNotACompletedSample(t *testing.T) {
	s, _ := speedFixture(t)
	request := httptest.NewRequest("POST", "/", strings.NewReader(strings.Repeat("x", 2048)))
	writer := httptest.NewRecorder()
	s.receiveTimedUploadFor(t.Context(), writer, request, http.NewResponseController(writer), time.Second, 1024)
	if strings.Contains(writer.Body.String(), "event: complete") || !strings.Contains(writer.Body.String(), "8 GiB") {
		t.Fatal(writer.Body.String())
	}
}

func TestTimedUploadFinalEventSurvivesDelayedResponseConsumption(t *testing.T) {
	s, _ := speedFixture(t)
	finished := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		_ = controller.EnableFullDuplex()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Connection", "close")
		_ = controller.Flush()
		s.receiveTimedUploadFor(r.Context(), w, r, controller, 100*time.Millisecond, 8<<30)
		finished <- r.Context().Err()
	}))
	defer server.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	senderDone := make(chan struct{})
	go func() {
		defer close(senderDone)
		for {
			if _, err := writer.Write(make([]byte, 1024)); err != nil {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	client := &http.Client{Timeout: 3 * time.Second}
	request, _ := http.NewRequest("POST", server.URL, reader)
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	// The final event must remain readable while the peer is still uploading.
	time.Sleep(400 * time.Millisecond)
	scanner := bufio.NewScanner(response.Body)
	confirmed := false
	for scanner.Scan() {
		if scanner.Text() == "event: complete" {
			confirmed = true
			break
		}
	}
	if !confirmed {
		t.Fatal("completion lost", scanner.Err())
	}
	writer.Close()
	<-senderDone
	_, _ = io.Copy(io.Discard, response.Body)
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal("server interrupted request before peer EOF", err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not finish cleanly")
	}
}
