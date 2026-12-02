package server

import (
	"context"
	"encoding/json"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

const uploadWindow = 10 * time.Second

type uploadMeasurement struct {
	mu          sync.Mutex
	owner       string
	logger      *slog.Logger
	created     time.Time
	state       model.UploadMeasurement
	started     time.Time
	closed      bool
	expiry      *time.Timer
	windowTimer *time.Timer
	dataCtx     context.Context
	dataCancel  context.CancelFunc
}

func (m *uploadMeasurement) dataContext() context.Context {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.dataCtx == nil {
		m.dataCtx, m.dataCancel = context.WithCancel(context.Background())
		if m.closed || m.state.Complete || m.state.Error != "" {
			m.dataCancel()
		}
	}
	return m.dataCtx
}

// Caller holds mu. Ending the meter must also end blocked reads, not just stop
// counting bytes while old large POSTs keep consuming tunnel capacity.
func (m *uploadMeasurement) endLocked(complete bool) {
	if complete && !m.state.Complete {
		if m.logger != nil {
			m.logger.Info("upload receiver window completed", "received_bytes", m.state.Bytes, "elapsed_ms", 10000)
		}
		m.state.Complete = true
		m.state.ElapsedMS = uploadWindow.Milliseconds()
	}
	if m.windowTimer != nil {
		m.windowTimer.Stop()
	}
	if m.dataCancel != nil {
		m.dataCancel()
	}
}
func (m *uploadMeasurement) stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.endLocked(false)
}
func (m *uploadMeasurement) snapshot() model.UploadMeasurement {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.started.IsZero() {
		elapsed := time.Since(m.started)
		m.state.ElapsedMS = min(elapsed, uploadWindow).Milliseconds()
		if elapsed >= uploadWindow && !m.closed && m.state.Error == "" {
			m.endLocked(true)
		}
	}
	return m.state
}
func (m *uploadMeasurement) add(n int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.state.Complete || m.state.Error != "" {
		return false
	}
	now := time.Now()
	if m.started.IsZero() {
		m.started = now
		if m.logger != nil {
			m.logger.Info("upload receiver first data", "wait_ms", now.Sub(m.created).Milliseconds())
		}
		m.windowTimer = time.AfterFunc(uploadWindow, func() {
			m.mu.Lock()
			defer m.mu.Unlock()
			if !m.closed && m.state.Error == "" {
				m.endLocked(true)
			}
		})
	}
	if now.Sub(m.started) >= uploadWindow {
		m.endLocked(true)
		return false
	}
	m.state.Bytes += int64(n)
	if m.state.Bytes >= 8<<30 {
		m.state.Error = "达到 8 GiB 流量上限，未测满 10 秒"
		m.endLocked(false)
		return false
	}
	return true
}

// Both authenticated HTTP clients and trusted NAS self-tests use this registry.
func (s *PrivateAPIService) manageUploadSession(owner, action, id string) (*uploadMeasurement, error) {
	s.uploadMu.Lock()
	if action == "create" {
		count := 0
		for _, m := range s.uploads {
			if m.owner == owner {
				count++
			}
		}
		if count >= 2 || len(s.uploads) >= 32 {
			s.uploadMu.Unlock()
			return nil, model.NewError(model.ErrorUnavailable, "too many upload measurements", false)
		}
		if s.uploads == nil {
			s.uploads = map[string]*uploadMeasurement{}
		}
		id = model.NewSpeedTestNonce()
		m := &uploadMeasurement{owner: owner, state: model.UploadMeasurement{ID: id}, created: time.Now(), logger: s.store.logger.With("upload_session_id", id, "device_id", owner)}
		m.logger.Info("upload receiver session created")
		s.uploads[id] = m
		m.expiry = time.AfterFunc(45*time.Second, func() {
			s.uploadMu.Lock()
			delete(s.uploads, id)
			s.uploadMu.Unlock()
			m.stop()
			m.logger.Info("upload receiver session expired", "received_bytes", m.snapshot().Bytes)
		})
	}
	m := s.uploads[id]
	if m == nil || m.owner != owner {
		s.uploadMu.Unlock()
		return nil, model.NewError(model.ErrorNotFound, "upload measurement not found", false)
	}
	if action == "close" {
		delete(s.uploads, id)
		m.expiry.Stop()
		m.stop()
		m.logger.Info("upload receiver session closed", "received_bytes", m.snapshot().Bytes)
	}
	s.uploadMu.Unlock()
	return m, nil
}

func (s *PrivateAPIService) uploadSession(w http.ResponseWriter, r *http.Request) {
	owner := r.Header.Get("X-FnCPN-Device")
	action := r.URL.Query().Get("uploadSession")
	id := r.URL.Query().Get("id")
	logger := s.store.logger.With("upload_session_id", id, "upload_action", action)
	reject := func(code model.ErrorCode, message string) {
		writeHTTPError(logger, w, r, model.NewError(code, message, false))
	}
	m, err := s.manageUploadSession(owner, action, id)
	if err != nil {
		writeHTTPError(logger, w, r, err)
		return
	}
	switch action {
	case "create", "status", "close":
	case "data":
		if r.ContentLength != 8<<20 {
			reject(model.ErrorInvalidArgument, "upload block must be 8 MiB")
			return
		}
		requestID := r.Header.Get("X-FnCPN-Upload-Request-ID")
		if len(requestID) != 12 {
			requestID = model.NewSpeedTestNonce()[:12]
		}
		logger = logger.With("upload_request_id", requestID)
		arrived := time.Now()
		var received int64
		var readError error
		logger.Info("upload receiver request arrived", "content_length", r.ContentLength, "session_age_ms", time.Since(m.created).Milliseconds())
		defer func() {
			state := m.snapshot()
			reason := "read_error"
			switch {
			case state.Complete:
				reason = "window_complete"
			case r.Context().Err() != nil:
				reason = "request_canceled"
			case received == r.ContentLength:
				reason = "body_complete"
			case m.dataContext().Err() != nil:
				reason = "session_closed"
			}
			logger.Info("upload receiver request exited", "end_reason", reason, "request_received_bytes", received, "session_received_bytes", state.Bytes, "elapsed_ms", state.ElapsedMS, "complete", state.Complete, "wall_elapsed_ms", time.Since(arrived).Milliseconds(), "read_error", readError)
		}()
		first := true
		controller := http.NewResponseController(w)
		readStopped := make(chan struct{})
		stopRead := context.AfterFunc(m.dataContext(), func() {
			_ = controller.SetReadDeadline(time.Now())
			close(readStopped)
		})
		defer func() {
			if !stopRead() {
				<-readStopped
			}
		}()
		// No full-duplex response is required. Partial requests count as they arrive;
		// status polling is independent of completion of this large POST.
		buf := make([]byte, 64<<10)
		for received < r.ContentLength {
			n, err := r.Body.Read(buf)
			readError = err
			if n > 0 && first {
				first = false
				logger.Info("upload receiver request first data", "wait_ms", time.Since(arrived).Milliseconds())
			}
			received += int64(n)
			if n > 0 && !m.add(n) {
				if r.ProtoMajor == 1 {
					w.Header().Set("Connection", "close")
				}
				break
			}
			if err != nil {
				if r.ProtoMajor == 1 {
					w.Header().Set("Connection", "close")
				}
				if !m.snapshot().Complete && (err != io.EOF || received != r.ContentLength) {
					return
				}
				break
			}
			if r.Context().Err() != nil {
				return
			}
		}
	default:
		reject(model.ErrorInvalidArgument, "invalid upload measurement action")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store, no-transform")
	w.Header().Set("X-FnCPN-Upload-Mode", "session-v1")
	_ = json.NewEncoder(w).Encode(m.snapshot())
}
