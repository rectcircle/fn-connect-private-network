package main

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

const (
	trayVariantConnected = "connected"
	trayVariantWorking   = "working"
	trayVariantAttention = "attention"
	trayVariantOffline   = "offline"
)

// trayState captures the observable menu bar icon and menu entries derived
// from the current daemon status.
type trayState struct {
	Locale           string
	Variant          string
	StatusLabel      string
	ToolTip          string
	PrimaryLabel     string
	PrimaryBusy      bool
	NeedsLogin       bool
	AdminEnabled     bool
	AutoStartEnabled bool
	WindowVisible    bool
}

// trayController abstracts the platform menu bar tray so headless tests can
// observe state transitions without creating a macOS NSStatusItem.
type trayController interface {
	Apply(state trayState)
	Destroy()
}

func trayVariantForStatus(st model.ClientStatus, daemonReachable, busy bool) string {
	if !daemonReachable {
		return trayVariantAttention
	}
	switch st.State {
	case model.ClientLocal, model.ClientDirect, model.ClientRelay:
		if busy {
			return trayVariantWorking
		}
		return trayVariantConnected
	case model.ClientProbing, model.ClientAuthorizing, model.ClientReconnecting:
		return trayVariantWorking
	case model.ClientError, model.ClientAuthRequired, model.ClientServerUnavailable:
		return trayVariantAttention
	default:
		if busy {
			return trayVariantWorking
		}
		return trayVariantOffline
	}
}

func loadTrayIcons(repoRoot string) map[string][]byte {
	variants := []string{
		trayVariantConnected,
		trayVariantWorking,
		trayVariantAttention,
		trayVariantOffline,
	}
	searchDirs := []string{}
	if repoRoot != "" {
		searchDirs = append(searchDirs, filepath.Join(repoRoot, "assets", "branding"))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		searchDirs = append(searchDirs,
			filepath.Join(exeDir, "..", "Resources"),
			filepath.Join(exeDir, "resources"),
		)
	}

	embedded := loadEmbeddedTrayIcons()
	icons := make(map[string][]byte, len(variants))
	for _, variant := range variants {
		names := []string{
			"Status-" + variant + "@2x.png",
			"Status-" + variant + ".png",
		}
		for _, dir := range searchDirs {
			loaded := false
			for _, name := range names {
				if data, err := os.ReadFile(filepath.Join(dir, name)); err == nil && len(data) > 0 {
					icons[variant] = data
					loaded = true
					break
				}
			}
			if loaded {
				break
			}
		}
		if len(icons[variant]) == 0 && len(embedded[variant]) > 0 {
			icons[variant] = embedded[variant]
		}
	}
	return icons
}

type trayActions struct {
	onShowWindow      func()
	onPrimaryAction   func()
	onRetry           func()
	onOpenLogin       func()
	onOpenAdmin       func()
	onOpenSettings    func()
	onToggleAutoStart func(enabled bool)
	onOpenDonate      func()
	onQuit            func()
}

type mygoTrayController struct {
	mu      sync.Mutex
	tray    *mygo.Tray
	icons   map[string][]byte
	actions trayActions
	tr      func(string) string
	last    trayState
	hasLast bool
}

func newMyGoTrayController(repoRoot string, tr func(string) string, actions trayActions) (*mygoTrayController, error) {
	icons := loadTrayIcons(repoRoot)
	initial := trayState{
		Variant:      trayVariantOffline,
		StatusLabel:  tr("尚未连接"),
		ToolTip:      "FnCPN · " + tr("尚未连接"),
		PrimaryLabel: tr("连接"),
		AdminEnabled: false,
	}
	ctrl := &mygoTrayController{
		icons:   icons,
		actions: actions,
		tr:      tr,
		last:    initial,
		hasLast: true,
	}
	opts := mygo.TrayOptions{
		ID:             trayAutosaveID,
		Icon:           icons[trayVariantOffline],
		IconIsTemplate: true,
		ToolTip:        initial.ToolTip,
		Menu:           ctrl.buildMenu(initial),
	}
	if len(opts.Icon) == 0 {
		opts.Title = "FnCPN"
	}
	tray, err := mygo.NewTray(opts)
	if err != nil {
		return nil, err
	}
	ctrl.tray = tray
	syncPlatformTrayMenu(trayAutosaveID, tr("开机自启"), initial.AutoStartEnabled)
	return ctrl, nil
}

func (c *mygoTrayController) buildMenu(st trayState) *mygo.Menu {
	items := []*mygo.MenuItem{
		{
			ID:    "show",
			Label: c.tr("打开 FnCPN"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onShowWindow != nil {
					c.actions.onShowWindow()
				}
			},
		},
		{Type: mygo.MenuItemSeparator},
		{
			ID:       "status",
			Label:    st.StatusLabel,
			Disabled: true,
		},
		{
			ID:       "primary",
			Label:    st.PrimaryLabel,
			Disabled: st.PrimaryBusy,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onPrimaryAction != nil {
					c.actions.onPrimaryAction()
				}
			},
		},
		{
			ID:       "retry",
			Label:    c.tr("重新检测"),
			Disabled: st.PrimaryBusy || st.NeedsLogin,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onRetry != nil {
					c.actions.onRetry()
				}
			},
		},
		{
			ID:       "login",
			Label:    c.tr("重新登录"),
			Hidden:   st.NeedsLogin,
			Disabled: st.PrimaryBusy,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onOpenLogin != nil {
					c.actions.onOpenLogin()
				}
			},
		},
		{
			ID:       "admin",
			Label:    c.tr("管理后台"),
			Hidden:   !st.AdminEnabled,
			Disabled: !st.AdminEnabled || st.PrimaryBusy,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onOpenAdmin != nil {
					c.actions.onOpenAdmin()
				}
			},
		},
		{Type: mygo.MenuItemSeparator},
		{
			ID:    "settings",
			Label: c.tr("设置…"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onOpenSettings != nil {
					c.actions.onOpenSettings()
				}
			},
		},
		{
			ID:      "autostart",
			Type:    mygo.MenuItemCheckbox,
			Label:   c.tr("开机自启"),
			Checked: st.AutoStartEnabled,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onToggleAutoStart != nil {
					c.actions.onToggleAutoStart(!st.AutoStartEnabled)
				}
			},
		},
		{
			ID:    "donate",
			Label: c.tr("官网 · 捐赠"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onOpenDonate != nil {
					c.actions.onOpenDonate()
				}
			},
		},
		{Type: mygo.MenuItemSeparator},
		{
			ID:    "quit",
			Label: c.tr("退出"),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if c.actions.onQuit != nil {
					c.actions.onQuit()
				}
			},
		},
	}
	return mygo.NewMenu(items)
}

func (c *mygoTrayController) Apply(st trayState) {
	c.mu.Lock()
	if c.tray == nil || (c.hasLast && c.last == st) {
		c.mu.Unlock()
		return
	}
	prevVariant := c.last.Variant
	c.last = st
	c.hasLast = true
	tray := c.tray
	icon := c.icons[st.Variant]
	c.mu.Unlock()

	if st.Variant != prevVariant && len(icon) > 0 {
		if err := tray.SetIcon(icon, true); err != nil {
			appLogger().Warn("tray set icon failed", "variant", st.Variant, "err", err)
		}
	}
	tray.SetToolTip(st.ToolTip)
	// Detach the previous NSMenu before installing the new snapshot, then eagerly
	// populate the mounted NSMenu so passive ObjC/AX reads and user opens both
	// observe the authoritative item list and checkbox state immediately.
	tray.SetMenu(nil)
	tray.SetMenu(c.buildMenu(st))
	syncPlatformTrayMenu(trayAutosaveID, c.tr("开机自启"), st.AutoStartEnabled)
}

func (c *mygoTrayController) Destroy() {
	c.mu.Lock()
	tray := c.tray
	c.tray = nil
	c.mu.Unlock()
	if tray != nil {
		tray.Destroy()
	}
}
