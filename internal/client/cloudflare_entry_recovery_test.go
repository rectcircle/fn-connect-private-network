package client

import (
	"context"
	"errors"
	"strings"
	"testing"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type entryRecoveryRemote struct {
	*fakeRemoteService
	read         func() (model.ClientConfiguration, error)
	versionError error
}

func (r *entryRecoveryRemote) CheckVersion(context.Context) error { return r.versionError }
func (r *entryRecoveryRemote) Configuration(context.Context, string) (model.ClientConfiguration, error) {
	return r.read()
}
func entryGatewayToken(cookies []Cookie) string {
	for _, c := range cookies {
		if c.Name == "fnos-token" {
			return c.Value
		}
	}
	return ""
}

func TestEntryFinalValidationLoadsLatestCookiesAndRecoversOnce(t *testing.T) {
	for _, mode := range []string{"already-rotated", "config-rejected", "version-rejected", "still-rejected"} {
		t.Run(mode, func(t *testing.T) {
			m, _, _, _, _ := coordinationFixture(t)
			cfg, _ := m.store.Load()
			old := nativeRecoveryFixture()
			old.FNID = cfg.FNID
			old.Token = "old"
			if err := m.store.SaveNativeSession(old); err != nil {
				t.Fatal(err)
			}
			token := "old"
			if mode == "already-rotated" {
				token = "fresh"
			}
			if err := m.store.SaveNativeGatewayCookies(cfg.FNID, token); err != nil {
				t.Fatal(err)
			}
			fresh := old
			fresh.Token = "fresh"
			auth := &rejectingNativeAuth{call: func(context.Context) (NativeSession, error) { return fresh, nil }}
			m.authenticator = auth
			created, read := 0, 0
			m.remote = func(fn string, cookies []Cookie, _ func([]Cookie) error) (RemoteService, error) {
				created++
				if fn != cfg.FNID {
					t.Fatal("wrong NAS")
				}
				token := entryGatewayToken(cookies)
				remote := &entryRecoveryRemote{fakeRemoteService: &fakeRemoteService{configuration: cfg.Configuration}, read: func() (model.ClientConfiguration, error) {
					read++
					if token != "fresh" || mode == "still-rejected" {
						return model.ClientConfiguration{}, explicitTokenRejection()
					}
					return cfg.Configuration, nil
				}}
				if token != "fresh" && mode == "version-rejected" {
					remote.versionError = explicitTokenRejection()
				}
				return remote, nil
			}
			result, err := m.currentEntryConfiguration(t.Context(), *cfg)
			if mode == "still-rejected" {
				if err == nil || auth.rejected.Load() != 1 || created != 2 {
					t.Fatal(err, auth.rejected.Load(), created)
				}
				return
			}
			if err != nil || result.DeviceID != cfg.Configuration.DeviceID {
				t.Fatal(result, err)
			}
			want := int32(1)
			if mode == "already-rotated" {
				want = 0
			}
			if auth.rejected.Load() != want || auth.regular.Load() != 0 || created != int(want)+1 || read < 1 {
				t.Fatal("wrong recovery/retry", auth.rejected.Load(), created, read)
			}
		})
	}
}

func TestEntryFinalValidationKeepsResultsWhenRecoveryFails(t *testing.T) {
	m, _, _, _, _ := coordinationFixture(t)
	cfg, _ := m.store.Load()
	m.cfResolver = cfTestResolver{}
	old := nativeRecoveryFixture()
	old.FNID = cfg.FNID
	if err := m.store.SaveNativeSession(old); err != nil {
		t.Fatal(err)
	}
	auth := &rejectingNativeAuth{call: func(context.Context) (NativeSession, error) {
		return NativeSession{}, model.NewError(model.ErrorAuthRequired, "long token expired", false)
	}}
	m.authenticator = auth
	m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
		return &entryRecoveryRemote{fakeRemoteService: &fakeRemoteService{}, read: func() (model.ClientConfiguration, error) {
			return model.ClientConfiguration{}, explicitTokenRejection()
		}}, nil
	}
	previous, _ := m.store.loadEntry(cfg.FNID)
	recommendation := model.CloudflareEntry{IPVersion: "4", IP: "104.16.231.132"}
	out := CloudflareEntryStatus{Stage: "testing", Samples: []cf.Sample{{IP: recommendation.IP, Mbps: 22, Complete: true}}, UploadSamples: []cf.Sample{{IP: recommendation.IP, Mbps: 2, Complete: true}}}
	if err := m.finishEntryResults(t.Context(), *cfg, model.CloudflareStatus{}, previous, recommendation, &out); err != nil {
		t.Fatal(err)
	}
	if out.Stage != "completed" || !out.ApplyBlocked || len(out.Samples) != 1 || len(out.UploadSamples) != 1 || !strings.Contains(out.Message, "重新登录") || out.Settings != recommendation || auth.rejected.Load() != 1 {
		t.Fatal(out, auth.rejected.Load())
	}
	saved, _ := m.store.loadEntry(cfg.FNID)
	if saved != previous {
		t.Fatal("validation failure changed settings")
	}
}

func TestEntryFinalValidationRejectsChangedIdentityAndDoesNotRecoverNetworkErrors(t *testing.T) {
	for _, mode := range []string{"identity", "network", "canceled", "success", "tunnel-changed"} {
		t.Run(mode, func(t *testing.T) {
			m, _, _, _, _ := coordinationFixture(t)
			cfg, _ := m.store.Load()
			m.cfResolver = cfTestResolver{}
			auth := &rejectingNativeAuth{call: func(context.Context) (NativeSession, error) {
				t.Error("unexpected recovery")
				return NativeSession{}, errors.New("unexpected recovery")
			}}
			m.authenticator = auth
			status := model.CloudflareStatus{Enabled: true, State: "ready", InstanceID: "entry", RelayURL: "wss://entry.trycloudflare.com/relay/v1/wireguard"}
			remoteCfg := cfg.Configuration
			remoteCfg.Cloudflare = status
			if mode == "tunnel-changed" {
				remoteCfg.Cloudflare.InstanceID = "new"
			}
			created := 0
			m.remote = func(string, []Cookie, func([]Cookie) error) (RemoteService, error) {
				created++
				return &entryRecoveryRemote{fakeRemoteService: &fakeRemoteService{}, read: func() (model.ClientConfiguration, error) {
					if mode == "network" {
						return model.ClientConfiguration{}, model.NewError(model.ErrorUnavailable, "network unavailable", true)
					}
					return remoteCfg, nil
				}}, nil
			}
			if mode == "identity" {
				changed := *cfg
				changed.FNID = "other"
				if err := m.store.Save(changed); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "canceled" {
				cancel()
			}
			previous, _ := m.store.loadEntry(cfg.FNID)
			recommendation := model.CloudflareEntry{IPVersion: "4", IP: "104.16.231.132"}
			out := CloudflareEntryStatus{Samples: []cf.Sample{{IP: recommendation.IP, Complete: true}}}
			err := m.finishEntryResults(ctx, *cfg, status, previous, recommendation, &out)
			if mode == "canceled" {
				if !errors.Is(err, context.Canceled) || out.Stage == "completed" {
					t.Fatal(err, out)
				}
				return
			}
			if err != nil || out.Stage != "completed" || out.ApplyBlocked != (mode != "success") || len(out.Samples) != 1 {
				t.Fatal(err, out)
			}
			if mode == "identity" && created != 0 {
				t.Fatal("stale NAS fetched")
			}
		})
	}
}
