package main

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/rectcircle/fn-connect-private-network/internal/client"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// app holds the minimal MyGo Phase 0 skeleton state, verifying that this
// standalone module can reuse internal/client, internal/model, localization/,
// and assets/branding without modifying the root module or internal/.
type app struct {
	status  *ui.Signal[model.ClientStatus]
	method  *ui.Signal[string]
	catalog map[string]string
}

func newApp(catalog map[string]string) *app {
	return &app{
		status:  ui.NewSignal(model.ClientStatus{}),
		method:  ui.NewSignal(client.MethodStatus),
		catalog: catalog,
	}
}

func (a *app) tr(zh string) string {
	if a.catalog != nil {
		if en, ok := a.catalog[zh]; ok && en != "" {
			return en
		}
	}
	return zh
}

func loadLocalizationCatalog(repoRoot string) (map[string]string, error) {
	raw, err := os.ReadFile(filepath.Join(repoRoot, "localization", "messages.json"))
	if err != nil {
		return nil, err
	}
	var catalog map[string]string
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, err
	}
	return catalog, nil
}

func brandingIconPath(repoRoot string) string {
	return filepath.Join(repoRoot, "assets", "branding", "AppIcon.png")
}

var (
	page  = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(12), s.Padding(24))
	title = s.Of(s.FontSize(24), s.FontWeight(s.Bold))
	muted = s.TextColor(s.Palette.TextMuted)
)

func (a *app) view() {
	ui.Column().Style(page).Children(func() {
		ui.Text("FnCPN (MyGo PoC)").Style(title)
		ui.Text(func() string {
			st := a.status.Get()
			if st.State != "" {
				return string(st.State)
			}
			return a.tr("尚未连接")
		}).Style(muted)
		ui.Row().Style(s.Gap(10)).Children(func() {
			ui.PrimaryButton(a.tr("连接")).OnClick(func() {
				a.method.Set(client.MethodConnect)
			})
			ui.Button(a.tr("断开连接")).OnClick(func() {
				a.method.Set(client.MethodDisconnect)
			})
		})
	})
}

func main() {
	catalog, _ := loadLocalizationCatalog(filepath.Join("..", "..", ".."))
	a := newApp(catalog)
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title:     "FnCPN",
			Width:     480,
			Height:    360,
			MinWidth:  320,
			MinHeight: 280,
			StateKey:  "main",
			Content:   ui.View(a.view),
		})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
