package client

import (
	"context"
	"errors"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"os"
	"testing"
)

func TestEntrySelectionProjectsLegacyPreferencesWithoutChangingThem(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	for _, tc := range []struct {
		smart, policy, want string
		index               int
	}{{"smart", "auto", "auto", 0}, {"smart", "off", "performance", 1}, {"smart", "on", "saving", 2}, {"manual", "on", "manual", 3}} {
		if err := m.persistSmartMode(cfg.FNID, tc.smart); err != nil {
			t.Fatal(err)
		}
		if _, err := m.SetCellularMode(t.Context(), cfg.FNID, tc.policy); err != nil {
			t.Fatal(err)
		}
		oldSmart, _ := os.ReadFile(m.smartPath())
		oldPolicy, _ := os.ReadFile(m.cellularPath())
		v, err := m.EntrySelection(t.Context())
		if err != nil || v.Mode != tc.want || v.Index != tc.index || v.Editable != (tc.want == "manual") || v.Smart == (tc.want == "manual") {
			t.Fatal(tc, v, err)
		}
		newSmart, _ := os.ReadFile(m.smartPath())
		newPolicy, _ := os.ReadFile(m.cellularPath())
		if string(oldSmart) != string(newSmart) || string(oldPolicy) != string(newPolicy) {
			t.Fatal("projection rewrote old preferences")
		}
	}
}

func TestEntrySelectionTransitionsAndNoopPreserveIdentity(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	if err := m.store.saveEntry(cfg.FNID, model.CloudflareEntry{IPVersion: "4", IP: "103.31.4.209", Source: "manual"}); err != nil {
		t.Fatal(err)
	}
	entryBefore, _ := os.ReadFile(m.store.entryPath())
	before, _ := os.ReadFile(m.store.path)
	for _, mode := range []string{"saving", "performance", "auto", "manual", "performance"} {
		v, err := m.SetEntrySelection(t.Context(), cfg.FNID, mode)
		if err != nil || v.Mode != mode || !v.Changed {
			t.Fatal(mode, v, err)
		}
		again, err := m.SetEntrySelection(t.Context(), cfg.FNID, mode)
		if err != nil || again.Changed {
			t.Fatal("no-op changed configuration", again, err)
		}
	}
	entryAfter, _ := os.ReadFile(m.store.entryPath())
	if string(entryBefore) != string(entryAfter) {
		t.Fatal("mode transition discarded pinned entry")
	}
	after, _ := os.ReadFile(m.store.path)
	if string(before) != string(after) {
		t.Fatal("mode transition rewrote identity")
	}
}

func TestEntrySelectionRollsBackPolicyWhenModeSwitchFails(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	_ = m.persistSmartMode(cfg.FNID, "manual")
	if _, err := m.SetCellularMode(t.Context(), cfg.FNID, "on"); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(m.cellularPath())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	m.smartCancel = cancel
	if _, err := m.SetEntrySelection(ctx, cfg.FNID, "performance"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(m.cellularPath())
	if string(before) != string(after) {
		t.Fatal("failed transition kept new global policy")
	}
	mode, _ := m.smartMode(cfg.FNID)
	if mode != "manual" {
		t.Fatal(mode)
	}
}

func TestEntrySelectionBeforeLoginCanControlDataPolicy(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	if err := os.Remove(m.store.path); err != nil {
		t.Fatal(err)
	}
	v, err := m.SetEntrySelection(t.Context(), "", "saving")
	if err != nil || v.Mode != "saving" || v.ManualAvailable || !m.cellularEnabled() {
		t.Fatal(v, err)
	}
	if _, err := m.SetEntrySelection(t.Context(), "", "manual"); err == nil {
		t.Fatal("manual mode accepted without NAS")
	}
}

// Display the detected network independently of an explicit transfer policy.
func TestEntrySelectionNetworkLabelDoesNotFollowPolicyOverride(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	m.smartSupported = true
	cfg, _ := m.store.Load()
	for _, metered := range []bool{false, true} {
		m.cellularNetwork = func() bool { return metered }
		for _, mode := range []string{"auto", "performance", "saving", "manual"} {
			if _, err := m.SetEntrySelection(t.Context(), cfg.FNID, mode); err != nil {
				t.Fatal(err)
			}
			view, err := m.EntrySelection(t.Context())
			if view.Titles[0] != map[bool]string{false: "自动（普通网络）", true: "自动（计费网络）"}[metered] {
				t.Fatal(view.Titles)
			}
			if err != nil {
				t.Fatal(err)
			}
			want := "普通网络"
			if metered {
				want = "计费网络"
			}
			if view.NetworkLabel != want || view.NetworkDetail == "" {
				t.Fatalf("mode=%s metered=%v: %+v", mode, metered, view)
			}
		}
	}
}
