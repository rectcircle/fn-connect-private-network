package client

import (
	"context"
	"errors"
	"strings"
)

// SharedEntrySettingsStore reads only the already-published NAS reference and
// shared entry preferences. It cannot read credentials or overwrite identity.
func SharedEntrySettingsStore(directory string) *ConfigStore {
	s := SharedLinkSettingsStore(directory)
	s.entryOnly = true
	return s
}

// IsEntryOperation is the single command boundary for an application-side core.
// In particular it never admits connection, authorization or tunnel speed tests.
func IsEntryOperation(method string) bool {
	switch method {
	case "cloudflare-entry", "cloudflare-entry-report", "cloudflare-entry-candidates", "entry-selection", "cloudflare-address", "prepare-cloudflare-entry", "prepare-entry-application", "set-cloudflare-entry", "optimize-cloudflare-entry", "optimize-smart-cloudflare":
		return true
	}
	return false
}
func (m *Manager) entryOnlyStatus(ctx context.Context) (CloudflareEntryStatus, error) {
	cfg, err := m.store.Load()
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	if cfg == nil {
		return CloudflareEntryStatus{}, errors.New("请先登录 NAS")
	}
	settings, err := m.store.loadEntry(cfg.FNID)
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	view, err := m.smartView(cfg.FNID)
	if err != nil {
		return CloudflareEntryStatus{}, err
	}
	out := CloudflareEntryStatus{FNID: cfg.FNID, Settings: settings, Smart: &view, Stage: "ready"}
	family := settings.WithDefaults().IPVersion
	available := m.entryIPv6Available(ctx, "")
	out.IPv6Available = &available
	if family == "6" && !available {
		family = "4"
		out.Message = "IPv6 不支持，已降级 IPv4"
	}
	out.EffectiveIPVersion = family
	out.Candidates = m.cachedEntryIPs(cfg.FNID, "", family)
	if settings.IP != "" && !strings.Contains(settings.IP, ":") {
		out.EffectiveIPVersion = "4"
	}
	return out, nil
}
