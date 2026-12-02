//go:build !windows

package command

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/ipc"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type entryCLIHandler struct {
	mu                               sync.Mutex
	calls                            []string
	requests                         []client.CloudflareEntryRequest
	drafts                           []cf.AddressDraft
	smart, block, confirm, unchanged bool
	started, canceled                chan struct{}
}

func entryCLIReport() client.EntrySnapshot {
	d, u := 20.0, 4.0
	return client.EntrySnapshot{CloudflareEntryStatus: client.CloudflareEntryStatus{FNID: "nas", Stage: "completed", TestedAt: "2026-11-22T01:02:03Z"}, View: cf.MeasurementView{Rows: []cf.MeasurementRow{{ID: "edge", IP: "104.16.1.1", Family: "4", Location: "SJC", Download: &d, Upload: &u, Eligible: true, Recommended: true, State: "complete", Status: "已完成"}}}}
}
func (h *entryCLIHandler) Handle(_ context.Context, r ipc.Request) ipc.Response {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, r.Method)
	switch r.Method {
	case client.MethodStatus:
		return ipc.Success(r.ID, model.ClientStatus{})
	case "entry-selection":
		var in struct {
			Mode string `json:"mode"`
		}
		_ = json.Unmarshal(r.Params, &in)
		return ipc.Success(r.ID, client.EntrySelectionView{FNID: "nas", Mode: in.Mode, NetworkLabel: "计费网络", Available: true})
	case "cloudflare-entry-report", "cloudflare-entry", "cloudflare-entry-candidates":
		return ipc.Success(r.ID, entryCLIReport())
	case "cloudflare-address":
		in, _ := ipc.DecodeParams[cf.AddressDraft](r)
		h.drafts = append(h.drafts, in)
		return ipc.Success(r.ID, cf.EditAddress(in))
	case "prepare-cloudflare-entry":
		in, _ := ipc.DecodeParams[client.EntryEditRequest](r)
		editor := cf.EditAddress(in.Address)
		return ipc.Success(r.ID, client.EntryEditPreview{Editor: editor, Settings: model.CloudflareEntry{IP: editor.IP, IPVersion: editor.Family}, Previous: model.CloudflareEntry{IPVersion: "4"}, Changed: !h.unchanged, Confirm: h.confirm})
	case "prepare-entry-application":
		in, _ := ipc.DecodeParams[client.EntryApplicationSelection](r)
		if in.FNID != "nas" || in.TestedAt != "2026-11-22T01:02:03Z" {
			return ipc.Failure(r.ID, model.NewError(model.ErrorInvalidArgument, "stale result", false))
		}
		return ipc.Success(r.ID, client.EntryApplicationPreview{Changed: !h.unchanged, Confirm: h.confirm, Request: client.CloudflareEntryRequest{FNID: "nas", Settings: model.CloudflareEntry{IP: in.IP, IPVersion: "4", Source: "calibrated", TestedAt: in.TestedAt}, ExpectedReportAt: in.TestedAt}})
	case "set-cloudflare-entry":
		in, _ := ipc.DecodeParams[client.CloudflareEntryRequest](r)
		h.requests = append(h.requests, in)
		return ipc.Success(r.ID, entryCLIReport())
	case "measurement-preview":
		action, review := "optimize-cloudflare-entry", true
		if h.smart {
			action, review = "optimize-smart-cloudflare", false
		}
		return ipc.Success(r.ID, client.MeasurementPreview{Title: "Traffic confirmation", Action: action, Review: review})
	}
	return ipc.Failure(r.ID, model.NewError(model.ErrorInvalidArgument, "unexpected method", false))
}
func (h *entryCLIHandler) HandleStream(ctx context.Context, r ipc.Request, emit func(ipc.Response) error) bool {
	if r.Method != "optimize-cloudflare-entry" && r.Method != "optimize-smart-cloudflare" {
		return false
	}
	h.mu.Lock()
	h.calls = append(h.calls, r.Method)
	block := h.block
	h.mu.Unlock()
	progress := entryCLIReport()
	progress.Stage = "testing"
	progress.View.Rows[0].State = "running"
	if err := emit(ipc.Success(r.ID, progress)); err != nil {
		return true
	}
	if block {
		close(h.started)
		<-ctx.Done()
		close(h.canceled)
		return true
	}
	_ = emit(ipc.Success(r.ID, entryCLIReport()))
	return true
}
func entryCLIFixture(t *testing.T, h *entryCLIHandler) (string, *bytes.Buffer, Environment) {
	t.Helper()
	dir, err := os.MkdirTemp("", "fncpn-entry-cli-")
	if err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "client.sock")
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- (ipc.Server{SocketPath: socket, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Handler: h}).Serve(ctx)
	}()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
		os.RemoveAll(dir)
	})
	waitForHealthcheck(t, socket, "client")
	out := new(bytes.Buffer)
	return socket, out, Environment{Stdin: strings.NewReader("n\n"), Stdout: out, Stderr: io.Discard}
}
func TestEntryCLIHelpUsesCanonicalName(t *testing.T) {
	for _, command := range []string{"cloudflare-entry", "entry"} {
		var out bytes.Buffer
		if err := runLinkCommand(t.Context(), []string{command, "--help"}, Environment{Stdout: &out}); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		if !strings.Contains(out.String(), "fncpn link cloudflare-entry status") {
			t.Fatalf("%s: %s", command, out.String())
		}
	}
}

func TestEntryCLIUsesBackendForModesAddressAndApplication(t *testing.T) {
	h := &entryCLIHandler{}
	socket, out, env := entryCLIFixture(t, h)
	run := func(args ...string) {
		t.Helper()
		if err := runLinkCommand(t.Context(), append(append([]string{"cloudflare-entry"}, args...), "--socket", socket), env); err != nil {
			t.Fatal(args, err)
		}
	}
	for _, mode := range []string{"auto", "performance", "saving", "manual"} {
		run("mode", mode, "--json")
	}
	run("address", "--family", "6", "--json")
	run("set", "--family", "4", "--prefix", "104.16.0.0/13", "--suffix", "16.1.1")
	run("set", "--ip", "2606:4700::6810:e784", "--json")
	run("refresh", "--family", "6", "--json")
	run("status", "--json")
	run("history")
	run("results")
	run("apply", "--recommended", "--yes", "--json")
	if !strings.Contains(out.String(), "SJC") || !strings.Contains(out.String(), "20.00 Mbps") {
		t.Fatal(out.String())
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.requests) != 3 || h.requests[0].Settings.IP != "104.16.1.1" || h.requests[1].Settings.IPVersion != "6" {
		t.Fatal(h.requests)
	}
	applied := h.requests[2]
	if applied.ExpectedReportAt != "2026-11-22T01:02:03Z" || applied.Settings.Source != "calibrated" || applied.Settings.TestedAt != applied.ExpectedReportAt {
		t.Fatal(applied)
	}
}
func TestEntryCLIConfirmationNoopAndInvalidArgumentsDoNotMutate(t *testing.T) {
	h := &entryCLIHandler{confirm: true}
	socket, _, env := entryCLIFixture(t, h)
	for _, args := range [][]string{{"optimize", "--json"}, {"set", "--ip", "104.16.1.1", "--json"}, {"apply", "--recommended", "--json"}, {"set", "--ip", "104.16.1.1"}, {"apply", "--recommended"}, {"optimize"}} {
		err := runEntryCommand(t.Context(), append(args, "--socket", socket), env)
		if strings.Contains(strings.Join(args, " "), "--json") && err == nil {
			t.Fatal("JSON bypassed confirmation", args)
		}
	}
	h.mu.Lock()
	if len(h.requests) != 0 {
		t.Fatal(h.requests)
	}
	h.unchanged = true
	h.mu.Unlock()
	if err := runEntryCommand(t.Context(), []string{"apply", "--recommended", "--socket", socket}, env); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"apply"}, {"apply", "--ip", "104.16.1.1", "--recommended"}, {"status", "--ip", "104.16.1.1"}, {"set"}, {"mode", "other"}, {"refresh", "--family", "5"}, {"set", "--ip", "8.8.8.8"}} {
		if err := runEntryCommand(t.Context(), append(args, "--socket", socket), env); err == nil {
			t.Fatal("invalid accepted", args)
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.requests) != 0 {
		t.Fatal(h.requests)
	}
}
func TestEntryCLIOptimizationUsesModePreviewStreamsAndDoesNotApplyManualResult(t *testing.T) {
	for _, smart := range []bool{false, true} {
		t.Run(map[bool]string{false: "manual", true: "smart"}[smart], func(t *testing.T) {
			h := &entryCLIHandler{smart: smart}
			socket, out, env := entryCLIFixture(t, h)
			if err := runEntryCommand(t.Context(), []string{"optimize", "--yes", "--json", "--socket", socket}, env); err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			if len(lines) != 2 {
				t.Fatal(out.String())
			}
			for _, line := range lines {
				var v client.EntrySnapshot
				if err := json.Unmarshal([]byte(line), &v); err != nil {
					t.Fatal(err)
				}
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if len(h.requests) != 0 {
				t.Fatal("CLI applied manual result", h.requests)
			}
			action := "optimize-cloudflare-entry"
			if smart {
				action = "optimize-smart-cloudflare"
			}
			if h.calls[len(h.calls)-1] != action {
				t.Fatal(h.calls)
			}
		})
	}
}
func TestEntryCLICancelClosesMeasurementStreamWithoutApplying(t *testing.T) {
	h := &entryCLIHandler{block: true, started: make(chan struct{}), canceled: make(chan struct{})}
	socket, _, env := entryCLIFixture(t, h)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runEntryCommand(ctx, []string{"optimize", "--yes", "--socket", socket}, env) }()
	select {
	case <-h.started:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not start")
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancellation lost")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("CLI did not cancel")
	}
	select {
	case <-h.canceled:
	case <-time.After(3 * time.Second):
		t.Fatal("daemon stream remained open")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.requests) != 0 {
		t.Fatal(h.requests)
	}
}

func TestEntryCLIConfirmationAndWatchCanBeCanceled(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := confirmEntry(ctx, Environment{Stdin: reader, Stderr: io.Discard}, false, false, "confirm")
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("prompt ignored cancellation")
		}
	case <-time.After(time.Second):
		t.Fatal("prompt blocked Ctrl-C")
	}
	h := &entryCLIHandler{}
	socket, _, env := entryCLIFixture(t, h)
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	go func() { done <- runEntryCommand(ctx, []string{"status", "--watch", "--json", "--socket", socket}, env) }()
	// Cancel before or during the first read: either context cancellation or normal
	// watcher shutdown is acceptable; it must never leave the process polling.
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watch ignored cancellation")
	}
}

func TestEntryCLIProgressKeepsScreeningAndCompletedCandidates(t *testing.T) {
	var out bytes.Buffer
	progress := entryCLIProgress{out: &out, printed: map[string]bool{}}
	update := func(status client.CloudflareEntryStatus, rows ...cf.MeasurementRow) {
		t.Helper()
		if err := progress.update(entryCLIResponse{CloudflareEntryStatus: status, View: cf.MeasurementView{Rows: rows}}); err != nil {
			t.Fatal(err)
		}
	}
	status := client.CloudflareEntryStatus{Stage: "screening", ScreenTotal: 200, ScreenChecked: 100, ScreenAvailable: 12}
	update(status)
	status.ScreenChecked = 200
	update(status)
	first := entryCLIReport().View.Rows[0]
	first.ID = first.IP
	status.Stage, status.CurrentIP, status.Candidate, status.Total = "testing", first.IP, 1, 2
	status.Direction, status.Mbps = "download", 19
	active := first
	active.State, active.Upload = "running", nil
	update(status, active)
	status.Direction, status.Mbps, status.ElapsedMS = "upload", 2.5, 3000
	update(status, active)
	status.Mbps, status.ElapsedMS = 4, 7500
	update(status, active)
	update(status, first)
	second := first
	second.ID, second.IP = "104.16.1.2", "104.16.1.2"
	status.CurrentIP, status.Candidate = second.IP, 2
	update(status, first)
	status.Stage = "completed"
	update(status, first, second)
	got := out.String()
	fragments := []string{"Screening complete | checked 200/200 | available 12 | selected 2\n", "Testing 1/2 | 104.16.1.1 SJC | download 19.00 Mbps", "104.16.1.1 SJC | download 20.00 Mbps | upload 2.50 Mbps 3.0 s", "download 20.00 Mbps | upload 4.00 Mbps 7.5 s", "IPv4 104.16.1.1", "Testing 2/2 | 104.16.1.2 |", "IPv4 104.16.1.2"}
	offset := 0
	for _, fragment := range fragments {
		i := strings.Index(got[offset:], fragment)
		if i < 0 {
			t.Fatalf("missing or out-of-order %q in %q", fragment, got)
		}
		offset += i + len(fragment)
	}
	if strings.Count(got, "IPv4 104.16.1.1") != 1 || progress.width != 0 {
		t.Fatalf("duplicate result or remaining live line: %q", got)
	}
}
