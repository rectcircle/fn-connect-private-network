package clienthost

import (
	"context"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

type controlTestRuntime struct {
	Runtime
	runs, starts, closes atomic.Int32
}

func (r *controlTestRuntime) Start() error                { r.starts.Add(1); return nil }
func (r *controlTestRuntime) Close(context.Context) error { r.closes.Add(1); return nil }
func (r *controlTestRuntime) Status() model.ClientStatus {
	return model.ClientStatus{State: model.ClientPaused}
}
func (r *controlTestRuntime) Run(ctx context.Context) { r.runs.Add(1); <-ctx.Done() }
func TestCommandOnlyHostDoesNotActivateMaintenance(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &controlTestRuntime{}
		h, _ := New(r)
		if err := h.StartCommands(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		var status model.ClientStatus
		if err := h.Call(t.Context(), "status", nil, &status); err != nil {
			t.Fatal(err)
		}
		if status.State != model.ClientPaused || r.starts.Load() != 1 || r.runs.Load() != 0 {
			t.Fatal(status, r.runs.Load())
		}
		if err := h.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		if r.closes.Load() != 1 || r.runs.Load() != 0 {
			t.Fatal("idle shutdown activated maintenance")
		}
		if err := h.Activate(); err == nil {
			t.Fatal("closed host activated")
		}
	})
}
func TestActivationPromotesExistingCoreExactlyOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &controlTestRuntime{}
		h, _ := New(r)
		if err := h.StartCommands(t.Context()); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := h.Activate(); err != nil {
			t.Fatal(err)
		}
		if err := h.Activate(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if r.runs.Load() != 1 || r.starts.Load() != 1 {
			t.Fatal("manager recreated or maintenance duplicated")
		}
		if err := h.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	})
}

func (r *controlTestRuntime) EntrySelection(context.Context) (client.EntrySelectionView, error) {
	return client.EntrySelectionView{Mode: "dns", Available: true}, nil
}
func (r *controlTestRuntime) SetEntrySelection(context.Context, string, string) (client.EntrySelectionView, error) {
	return client.EntrySelectionView{Mode: "dns", Available: true}, nil
}
func TestCommandOnlyCoreKeepsEntryCapabilityWithoutStartingVPN(t *testing.T) {
	r := &controlTestRuntime{}
	h, _ := New(r)
	if err := h.StartCommands(t.Context()); err != nil {
		t.Fatal(err)
	}
	defer h.Close(t.Context())
	var view client.EntrySelectionView
	if err := h.Call(t.Context(), "entry-selection", nil, &view); err != nil || view.Mode != "dns" || !view.Available {
		t.Fatal("entry API unavailable without VPN maintenance", view, err)
	}
	if r.runs.Load() != 0 {
		t.Fatal("entry API activated VPN maintenance")
	}
}
