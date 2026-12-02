package client

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type cellularPreference struct {
	Version int    `json:"version"`
	Mode    string `json:"mode"`
}
type CellularEntryView struct {
	Mode        string   `json:"mode"`
	Enabled     bool     `json:"enabled"`
	Index       int      `json:"index"`
	Titles      []string `json:"titles"`
	Description string   `json:"description"`
}

func (m *Manager) cellularPath() string {
	return filepath.Join(filepath.Dir(m.store.entryPath()), "cloudflare-cellular.json")
}
func readCellularPreference(path string) (cellularPreference, error) {
	p := cellularPreference{Version: 1, Mode: "auto"}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	if len(b) > 4096 {
		return p, errors.New("cellular preference is too large")
	}
	p = cellularPreference{}
	if err = model.DecodeStrict(b, &p); err != nil {
		return p, err
	}
	if p.Version != 1 || (p.Mode != "auto" && p.Mode != "on" && p.Mode != "off") {
		return p, errors.New("unsupported cellular preference schema or mode")
	}
	return p, nil
}
func (m *Manager) cellularView() CellularEntryView {
	v := CellularEntryView{Mode: "auto", Titles: []string{"跟随系统", "始终开启", "始终关闭"}}
	p, err := readCellularPreference(m.cellularPath())
	if err != nil {
		v.Enabled = true
		v.Description = "设置读取失败，已暂停自动入口优选"
		return v
	}
	v.Mode = p.Mode
	switch v.Mode {
	case "on":
		v.Enabled = true
		v.Index = 1
		v.Description = "已开启：暂停自动入口优选，仍可手动触发。"
	case "off":
		v.Index = 2
		v.Description = "已关闭：允许自动入口优选。"
	default:
		detect := m.cellularNetwork
		if detect == nil {
			detect = m.systemMeteredNetwork
		}
		v.Enabled = detect()
		if v.Enabled {
			v.Description = "跟随系统：已开启，暂停自动入口优选。"
		} else {
			v.Description = "跟随系统：未开启。"
		}
	}
	return v
}
func (m *Manager) CellularMode() CellularEntryView { return m.cellularView() }
func (m *Manager) cellularEnabled() bool           { return m.cellularView().Enabled }
func (m *Manager) SetCellularMode(ctx context.Context, fn, mode string) (CellularEntryView, error) {
	if err := ctx.Err(); err != nil {
		return CellularEntryView{}, err
	}
	if mode != "auto" && mode != "on" && mode != "off" {
		return CellularEntryView{}, errors.New("无效的蜂窝数据模式")
	}
	m.cfEntryEdit.Lock()
	defer m.cfEntryEdit.Unlock()
	return m.setCellularModeLocked(ctx, fn, mode)
}
func (m *Manager) setCellularModeLocked(ctx context.Context, fn, mode string) (CellularEntryView, error) {
	cfg, err := m.store.Load()
	if err == nil && fn != "" && (cfg == nil || cfg.FNID != fn) {
		err = errors.New("NAS changed")
	}
	if err == nil {
		var unlock func()
		unlock, err = m.store.lockSharedLinks()
		if err == nil {
			_, err = readCellularPreference(m.cellularPath())
			var b []byte
			if err == nil {
				b, err = json.Marshal(cellularPreference{Version: 1, Mode: mode})
			}
			if err == nil {
				err = writeClientFileAtomic(m.cellularPath(), b)
			}
			unlock()
		}
	}
	if err != nil {
		return CellularEntryView{}, err
	}
	m.logger.Info("cellular data preference updated", "mode", mode)
	return m.cellularView(), nil
}

type automaticEntrySelectionKey struct{}

func (m *Manager) systemMeteredNetwork() bool {
	if snapshot, err := m.probe.Snapshot(); err == nil && snapshot.Metered {
		return true
	}
	return systemCellularNetwork()
}

// NetworkManager NMMetered values: YES=1, GUESS_YES=3; a uint32 D-Bus reply.
func networkManagerMetered(raw string) bool {
	fields := strings.Fields(raw)
	return len(fields) == 2 && fields[0] == "u" && (fields[1] == "1" || fields[1] == "3")
}
