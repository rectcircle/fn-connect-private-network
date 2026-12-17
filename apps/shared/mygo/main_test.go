package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
)

func TestRepoReuseAndView(t *testing.T) {
	repoRoot := filepath.Join("..", "..", "..")

	catalog, err := loadLocalizationCatalog(repoRoot)
	if err != nil {
		t.Fatalf("load localization/messages.json: %v", err)
	}
	if got := catalog["尚未连接"]; got != "Not connected" {
		t.Fatalf("unexpected translation for 尚未连接: %q", got)
	}

	iconInfo, err := os.Stat(brandingIconPath(repoRoot))
	if err != nil {
		t.Fatalf("stat assets/branding/AppIcon.png: %v", err)
	}
	if iconInfo.Size() == 0 {
		t.Fatalf("assets/branding/AppIcon.png is empty")
	}

	a := newApp(catalog)
	tt := ui.NewTester(a.view, 480, 360)
	if !tt.HasText("FnCPN (MyGo PoC)") || !tt.HasText("Not connected") {
		t.Fatalf("unexpected initial texts: %q", tt.Texts())
	}
	if err := tt.Click("Connect"); err != nil {
		t.Fatal(err)
	}
	if a.method.Peek() != client.MethodConnect {
		t.Fatalf("expected method %q, got %q", client.MethodConnect, a.method.Peek())
	}
	if err := tt.Click("Disconnect"); err != nil {
		t.Fatal(err)
	}
	if a.method.Peek() != client.MethodDisconnect {
		t.Fatalf("expected method %q, got %q", client.MethodDisconnect, a.method.Peek())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read outside any binding: %v", u)
	}
}
