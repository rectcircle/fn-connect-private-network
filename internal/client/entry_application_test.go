package client

import (
	"context"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"testing"
	"time"
)

func TestEntryApplicationOwnsMetadataAndRevalidatesSelectedResult(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	previous, _ := m.store.loadEntry(cfg.FNID)
	snapshot, _ := m.probe.Snapshot()
	ip := "2606:4700::6810:e784"
	report := CloudflareEntryStatus{FNID: cfg.FNID, Stage: "completed", Rounds: 1, TestedAt: time.Now().UTC().Format(time.RFC3339), NetworkFingerprint: snapshot.Fingerprint(), PreviousSettings: &previous, Candidates: []string{ip}, Samples: []cf.Sample{{IP: ip, Complete: true, Mbps: 20}}, UploadSamples: []cf.Sample{{IP: ip, Complete: true, Mbps: 4}}}
	if err := m.store.saveEntryReport(cfg.FNID, report); err != nil {
		t.Fatal(err)
	}
	in := EntryApplicationSelection{FNID: cfg.FNID, IP: ip, TestedAt: report.TestedAt}
	preview, err := m.PrepareEntryApplication(t.Context(), in)
	if err != nil || !preview.Changed || preview.Confirm || preview.Request.Settings.Source != "calibrated" || preview.Request.Settings.IPVersion != "6" || preview.Request.ExpectedReportAt != report.TestedAt {
		t.Fatal(preview, err)
	}
	m.setStatus(model.ClientRelay, "cloudflare", "test", nil)
	preview, err = m.PrepareEntryApplication(t.Context(), in)
	if err != nil || !preview.Confirm {
		t.Fatal(preview, err)
	}
	// A stale popup cannot apply after a newer report arrives.
	report.TestedAt = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if err = m.store.saveEntryReport(cfg.FNID, report); err != nil {
		t.Fatal(err)
	}
	if _, err = m.SetCloudflareEntry(t.Context(), preview.Request); err == nil {
		t.Fatal("replaced report accepted")
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if after != previous {
		t.Fatal("rejected apply changed preferences")
	}
}

func TestEntryApplicationRejectsFailureNetworkChangeAndExpiredReport(t *testing.T) {
	for _, failure := range []string{"failed-upload", "network-changed", "expired", "apply-blocked", "settings-changed"} {
		t.Run(failure, func(t *testing.T) {
			m, _, _, _, _ := coordinationFixture(t)
			cfg, _ := m.store.Load()
			previous, _ := m.store.loadEntry(cfg.FNID)
			snapshot, _ := m.probe.Snapshot()
			ip := "104.16.1.1"
			report := CloudflareEntryStatus{Stage: "completed", Rounds: 1, TestedAt: time.Now().UTC().Format(time.RFC3339), NetworkFingerprint: snapshot.Fingerprint(), PreviousSettings: &previous, Samples: []cf.Sample{{IP: ip, Complete: true, Mbps: 20}}, UploadSamples: []cf.Sample{{IP: ip, Complete: true, Mbps: 4}}}
			switch failure {
			case "failed-upload":
				report.UploadSamples[0].Complete = false
			case "network-changed":
				report.NetworkFingerprint = "another-network"
			case "expired":
				report.TestedAt = time.Now().Add(-25 * time.Hour).UTC().Format(time.RFC3339)
			case "apply-blocked":
				report.ApplyBlocked = true
			case "settings-changed":
				value := model.CloudflareEntry{IPVersion: "4", IP: "104.16.1.2"}
				if err := m.store.saveEntry(cfg.FNID, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.store.saveEntryReport(cfg.FNID, report); err != nil {
				t.Fatal(err)
			}
			if _, err := m.PrepareEntryApplication(t.Context(), EntryApplicationSelection{FNID: cfg.FNID, IP: ip, TestedAt: report.TestedAt}); err == nil {
				t.Fatal("invalid result accepted")
			}
		})
	}
}

func TestEntryApplicationUnchangedDoesNotApplyOrProbe(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	previous := model.CloudflareEntry{IPVersion: "4", IP: "104.16.1.1", Source: "manual"}
	if err := m.store.saveEntry(cfg.FNID, previous); err != nil {
		t.Fatal(err)
	}
	snapshot, _ := m.probe.Snapshot()
	report := CloudflareEntryStatus{Stage: "completed", Rounds: 1, TestedAt: time.Now().UTC().Format(time.RFC3339), NetworkFingerprint: snapshot.Fingerprint(), PreviousSettings: &previous, Samples: []cf.Sample{{IP: previous.IP, Complete: true, Mbps: 20}}, UploadSamples: []cf.Sample{{IP: previous.IP, Complete: true, Mbps: 4}}}
	if err := m.store.saveEntryReport(cfg.FNID, report); err != nil {
		t.Fatal(err)
	}
	m.cfPublicProbe = func(context.Context, string) (cf.ClientProbe, error) {
		t.Fatal("unchanged entry triggered probe")
		return cf.ClientProbe{}, nil
	}
	preview, err := m.PrepareEntryApplication(t.Context(), EntryApplicationSelection{FNID: cfg.FNID, IP: previous.IP, TestedAt: report.TestedAt})
	if err != nil || preview.Changed || preview.Confirm {
		t.Fatal(preview, err)
	}
	if _, err = m.SetCloudflareEntry(t.Context(), preview.Request); err != nil {
		t.Fatal(err)
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if after != previous {
		t.Fatal("unchanged apply rewrote metadata")
	}
}

func TestManualEntryNoopDoesNotContactNAS(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	previous := model.CloudflareEntry{IPVersion: "4", IP: "104.16.1.1", Source: "manual"}
	if err := m.store.saveEntry(cfg.FNID, previous); err != nil {
		t.Fatal(err)
	}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		t.Fatal("unchanged manual setting contacted NAS")
		return nil, nil
	}
	m.cfPublicProbe = func(context.Context, string) (cf.ClientProbe, error) {
		t.Fatal("unchanged manual setting probed network")
		return cf.ClientProbe{}, nil
	}
	result, err := m.SetCloudflareEntry(t.Context(), CloudflareEntryRequest{FNID: cfg.FNID, ManualAddress: true, Settings: previous, ExpectedSettings: &previous})
	if err != nil || result.Settings != previous {
		t.Fatal(result, err)
	}
}

func TestEntryApplicationAppliesBackendMetadataWithoutNASControlPlane(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	previous, _ := m.store.loadEntry(cfg.FNID)
	snapshot, _ := m.probe.Snapshot()
	ip := "104.16.1.1"
	report := CloudflareEntryStatus{Stage: "completed", Rounds: 1, TestedAt: time.Now().UTC().Format(time.RFC3339), NetworkFingerprint: snapshot.Fingerprint(), PreviousSettings: &previous, Candidates: []string{ip}, Samples: []cf.Sample{{IP: ip, Complete: true, Mbps: 20}}, UploadSamples: []cf.Sample{{IP: ip, Complete: true, Mbps: 4}}}
	if err := m.store.saveEntryReport(cfg.FNID, report); err != nil {
		t.Fatal(err)
	}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		t.Fatal("public result application contacted NAS control plane")
		return nil, nil
	}
	preview, err := m.PrepareEntryApplication(t.Context(), EntryApplicationSelection{FNID: cfg.FNID, IP: ip, TestedAt: report.TestedAt})
	if err != nil {
		t.Fatal(err)
	}
	// The daemon derives family and calibration provenance again at application.
	preview.Request.Settings.IPVersion = "6"
	preview.Request.Settings.Source = "client-value"
	preview.Request.Settings.TestedAt = "client-value"
	result, err := m.SetCloudflareEntry(t.Context(), preview.Request)
	if err != nil || result.Settings.IP != ip || result.Settings.IPVersion != "4" || result.Settings.Source != "calibrated" || result.Settings.TestedAt != report.TestedAt {
		t.Fatal(result, err)
	}
}

func TestEntryReportReadsLocalResultsWithoutNASOrPreferenceChanges(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	previous, _ := m.store.loadEntry(cfg.FNID)
	saved := CloudflareEntryStatus{Stage: "completed", TestedAt: "2026-11-22T06:00:00Z", Candidates: []string{"104.16.1.1"}}
	if err := m.store.saveEntryReport(cfg.FNID, saved); err != nil {
		t.Fatal(err)
	}
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		t.Fatal("report reader contacted NAS")
		return nil, nil
	}
	result, err := m.CloudflareEntryReport(t.Context())
	if err != nil || result.FNID != cfg.FNID || result.TestedAt != saved.TestedAt || len(result.Candidates) != 1 {
		t.Fatal(result, err)
	}
	after, _ := m.store.loadEntry(cfg.FNID)
	if after != previous {
		t.Fatal("report read changed preferences")
	}
}
