package client

import (
	"context"
	"encoding/json"
	"errors"
	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"net/url"
	"os"
	"path/filepath"
)

// DNS mode is independent of the public candidate pool and throughput tests.
// Resolve on every new connection, preserving the configured resolver policy.
func (m *Manager) dnsDestination(ctx context.Context, relay string) (context.Context, error) {
	u, err := url.Parse(relay)
	if err != nil {
		return ctx, err
	}
	family := "4"
	if m.entryIPv6Available(ctx, "") {
		family = "auto"
	}
	ips, err := cf.Candidates(ctx, m.cfResolver, u.Hostname(), family)
	if err != nil {
		m.logger.Warn("Cloudflare DNS entry resolution failed")
		return ctx, err
	}
	m.logger.Info("Cloudflare DNS entry resolved", "candidateCount", len(ips))
	return context.WithValue(context.WithValue(ctx, cloudflareDestinationKey{}, &cfDialSelection{ips: ips}), sharedRelayDialKey{}, sharedRelayDial{}), nil
}

// A separate optional schema keeps smart/manual schema 1 readable unchanged.
type dnsEntryPreferences struct {
	Version int             `json:"version"`
	NAS     map[string]bool `json:"nas"`
}

func (m *Manager) dnsEntryPath() string {
	return filepath.Join(filepath.Dir(m.smartPath()), "cloudflare-dns.json")
}
func (m *Manager) readDNSEntries() (dnsEntryPreferences, error) {
	p := dnsEntryPreferences{Version: 1, NAS: map[string]bool{}}
	b, err := os.ReadFile(m.dnsEntryPath())
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if len(b) > maxLocalConfigSize {
		return p, errors.New("DNS entry preferences too large")
	}
	if err = model.DecodeStrict(b, &p); err != nil {
		return p, err
	}
	if p.Version != 1 || p.NAS == nil {
		return p, errors.New("unsupported DNS entry preferences schema")
	}
	return p, nil
}
func (m *Manager) dnsEntryEnabled(fn string) (bool, error) {
	p, err := m.readDNSEntries()
	return p.NAS[fn], err
}
func (m *Manager) writeDNSEntryMode(fn string, enabled bool) error {
	unlock, err := m.store.lockSharedLinks()
	if err != nil {
		return err
	}
	defer unlock()
	p, err := m.readDNSEntries()
	if err != nil {
		return err
	}
	if p.NAS[fn] == enabled {
		return nil
	}
	if enabled {
		p.NAS[fn] = true
	} else {
		delete(p.NAS, fn)
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writeClientFileAtomic(m.dnsEntryPath(), b)
}
