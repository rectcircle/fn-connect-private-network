package main

import (
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// TestLoginPlaceholdersTrackLocaleSwitch guards C3: runtime zh -> en locale
// switching must update TextInput placeholders reactively (via a.trFn, not a.trPeek).
func TestLoginPlaceholdersTrackLocaleSwitch(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	backend := newPhase1Backend(model.ClientStatus{State: model.ClientUnconfigured})
	a := newApp(catalog, backend)
	a.setLocale("zh-Hans")

	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer func() {
		a.stop()
		tt.Close()
	}()

	waitUntil(t, tt, "login panel shown", func() bool {
		return a.showLogin.Peek()
	})
	tt.Frame()

	collectPlaceholders := func() []string {
		var out []string
		for _, info := range tt.AccessAll() {
			if info.Placeholder != "" {
				out = append(out, info.Placeholder)
			}
		}
		return out
	}

	zhPlaceholders := collectPlaceholders()
	for _, want := range []string{"例如 home-nas", "fnOS 用户名", "fnOS 密码"} {
		if !slices.Contains(zhPlaceholders, want) {
			t.Fatalf("expected initial zh placeholder %q in %v", want, zhPlaceholders)
		}
	}

	a.postUI(func(*ui.Context) {
		a.setLocale("en")
	})
	waitUntil(t, tt, "locale switched to en", func() bool {
		return a.lang.Peek() == "en"
	})
	tt.Frame()
	tt.Frame()

	enPlaceholders := collectPlaceholders()
	for _, want := range []string{"For example, home-nas", "fnOS username", "fnOS password"} {
		if !slices.Contains(enPlaceholders, want) {
			t.Fatalf("expected en placeholder %q after runtime locale switch, got %v", want, enPlaceholders)
		}
	}
	for _, stale := range []string{"例如 home-nas", "fnOS 用户名", "fnOS 密码"} {
		if slices.Contains(enPlaceholders, stale) {
			t.Fatalf("stale zh placeholder %q remained after runtime locale switch: %v", stale, enPlaceholders)
		}
	}
}

// TestExternalAuthURIPreservesLoginMessage guards C6: handleExternalAuthURI
// triggers detectAccessCode in the background, which must not wipe the
// external-auth prompt banner set in loginMessage.
func TestExternalAuthURIPreservesLoginMessage(t *testing.T) {
	catalog, err := loadEmbeddedCatalog()
	if err != nil {
		t.Fatalf("loadEmbeddedCatalog: %v", err)
	}
	backend := newPhase1Backend(model.ClientStatus{State: model.ClientUnconfigured})
	a := newApp(catalog, backend)
	a.setLocale("zh-Hans")

	tt := ui.NewTester(a.view, mainWindowWidth, mainWindowHeight)
	defer func() {
		a.stop()
		tt.Close()
	}()

	waitUntil(t, tt, "login panel shown", func() bool {
		return a.showLogin.Peek()
	})

	rawURI := (&url.URL{
		Scheme:   "fncpn",
		Host:     "authorize",
		Path:     "/home-nas",
		RawQuery: "request=req-42",
	}).String()
	a.handleExternalAuthURI(rawURI)

	waitUntil(t, tt, "deeplink prefill and detectAccessCode settled", func() bool {
		return a.fnID.Peek() == "home-nas" && !a.detectingAccessCode.Peek()
	})
	tt.Frame()

	msg := a.loginMessage.Peek()
	if !strings.Contains(msg, "已收到外部授权请求，请登录确认") || !strings.Contains(msg, "req-42") {
		t.Fatalf("expected external auth prompt to remain visible after detectAccessCode, got %q", msg)
	}
}
