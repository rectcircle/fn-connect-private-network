// Package clienthost embeds the client daemon in a system-owned lifecycle.
// It has no UI dependencies; closing a UI must never close its Host.
package clienthost

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// Runtime is implemented by client.Manager. Platform dependencies are injected
// when constructing that manager, before attaching it to the system host.
type Runtime interface {
	client.Runtime
	Start() error
	Run(context.Context)
	Close(context.Context) error
}

// Host is single-use. The platform lifecycle owns startup, activation and Close;
// UI clients only receive command interfaces. A stopped host needs a fresh manager.
type Host struct {
	mu        sync.Mutex
	runtime   Runtime
	service   *client.Service
	ctx       context.Context
	cancel    context.CancelFunc
	runDone   chan struct{}
	closed    bool
	transport NativeTransport
	calls     sync.WaitGroup
}

func New(runtime Runtime) (*Host, error) {
	if runtime == nil {
		return nil, errors.New("client runtime is required")
	}
	return &Host{runtime: runtime, service: client.NewWithRuntime(runtime)}, nil
}

func (h *Host) Start(parent context.Context) error { return h.start(parent, true) }

// StartCommands exposes commands without starting automatic connection maintenance.
func (h *Host) StartCommands(parent context.Context) error { return h.start(parent, false) }

func (h *Host) start(parent context.Context, active bool) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return errors.New("client host is closed")
	}
	if h.ctx != nil {
		return errors.New("client host is already started")
	}
	if err := parent.Err(); err != nil {
		return err
	}
	if err := h.runtime.Start(); err != nil {
		return err
	}
	h.ctx, h.cancel = context.WithCancel(parent)
	if active {
		h.activateLocked()
	}
	return nil
}

// Activate promotes a command-only core without replacing its manager or APIs.
func (h *Host) Activate() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ctx == nil || h.closed || h.ctx.Err() != nil {
		return errors.New("client host is not running")
	}
	h.activateLocked()
	return nil
}
func (h *Host) activateLocked() {
	if h.runDone != nil {
		return
	}
	done := make(chan struct{})
	h.runDone = done
	ctx := h.ctx
	go func() { defer close(done); h.runtime.Run(ctx) }()
}

// Call preserves the existing daemon command contract without opening a socket.
// Cancelling an individual UI request does not cancel the host lifetime.
func (h *Host) Call(ctx context.Context, method string, params, result any) error {
	if method == "native-transport" {
		descriptor, err := h.nativeTransport()
		if err != nil {
			return err
		}
		if result == nil {
			return nil
		}
		raw, err := json.Marshal(descriptor)
		if err != nil {
			return err
		}
		return json.Unmarshal(raw, result)
	}
	h.mu.Lock()
	if h.ctx == nil || h.closed || h.ctx.Err() != nil {
		h.mu.Unlock()
		return model.NewError(model.ErrorUnavailable, "client service is not running", true)
	}
	h.calls.Add(1)
	hostContext := h.ctx
	h.mu.Unlock()
	defer h.calls.Done()
	callContext, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(hostContext, cancel)
	defer stop()
	defer cancel()
	if err := callContext.Err(); err != nil {
		return err
	}
	request, err := ipc.NewRequest("embedded", method, params)
	if err != nil {
		return err
	}
	response := h.service.Handle(callContext, request)
	if !response.OK {
		return response.Error
	}
	if result == nil || len(response.Result) == 0 {
		return nil
	}
	return json.Unmarshal(response.Result, result)
}

// Stream uses the same service dispatch as socket IPC. The caller owns the
// subscription; cancellation never stops the system-owned host.
func (h *Host) Stream(ctx context.Context, method string, params any, receive func(json.RawMessage) (bool, error)) error {
	h.mu.Lock()
	if h.ctx == nil || h.closed || h.ctx.Err() != nil {
		h.mu.Unlock()
		return model.NewError(model.ErrorUnavailable, "client service is not running", true)
	}
	h.calls.Add(1)
	lifetime := h.ctx
	h.mu.Unlock()
	defer h.calls.Done()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(lifetime, cancel)
	defer stop()
	if err := ctx.Err(); err != nil {
		return err
	}
	request, err := ipc.NewRequest("embedded", method, params)
	if err != nil {
		return err
	}
	var deliveryErr error
	finished := false
	emit := func(response ipc.Response) error {
		if finished {
			return deliveryErr
		}
		if !response.OK {
			deliveryErr = response.Error
			finished = true
			cancel()
			return deliveryErr
		}
		done, err := receive(response.Result)
		if err != nil || done {
			finished = true
			deliveryErr = err
			cancel()
		}
		return err
	}
	if !h.service.HandleStream(ctx, request, emit) {
		_ = emit(h.service.Handle(ctx, request))
	}
	if deliveryErr != nil {
		return deliveryErr
	}
	if finished {
		return nil
	}
	return ctx.Err()
}

// Close cancels admitted calls and waits for them and the run loop before
// releasing network resources. A deadline leaves cleanup retryable.
func (h *Host) Close(ctx context.Context) error {
	h.mu.Lock()
	h.closed = true
	if h.cancel == nil {
		h.mu.Unlock()
		return nil
	}
	h.cancel()
	done := h.runDone
	h.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	callsDone := make(chan struct{})
	go func() { h.calls.Wait(); close(callsDone) }()
	select {
	case <-callsDone:
	case <-ctx.Done():
		return ctx.Err()
	}
	// Serialize repeated cleanup attempts; Manager.Close is idempotent.
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.runtime.Close(ctx)
}
