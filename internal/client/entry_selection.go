package client

import (
	"context"
	"errors"
	"os"
)

type EntrySelectionView struct {
	NetworkLabel    string   `json:"networkLabel"`
	NetworkDetail   string   `json:"networkDetail"`
	Changed         bool     `json:"changed"`
	FNID            string   `json:"fnId"`
	Mode            string   `json:"mode"`
	Index           int      `json:"index"`
	Titles          []string `json:"titles"`
	Description     string   `json:"description"`
	Smart           bool     `json:"smart"`
	Editable        bool     `json:"editable"`
	Action          string   `json:"action"`
	Available       bool     `json:"available"`
	ManualAvailable bool     `json:"manualAvailable"`
}

// Project existing schema-one preferences into one user-facing dimension.
// Keeping their formats unchanged preserves entry history and rollback support.
func (m *Manager) EntrySelection(ctx context.Context) (EntrySelectionView, error) {
	v := EntrySelectionView{Titles: []string{"自动（普通网络）", "优先性能", "节省流量", "手动指定", "DNS 解析"}, Action: "触发选择", Smart: true}
	if !m.smartSupported {
		return v, errors.New("入口选择不可用")
	}
	if err := ctx.Err(); err != nil {
		return v, err
	}
	cfg, err := m.store.Load()
	if err != nil {
		return v, err
	}
	detect := m.cellularNetwork
	if detect == nil {
		detect = m.systemMeteredNetwork
	}
	metered := detect()
	v.NetworkLabel = "普通网络"
	v.NetworkDetail = "未检测到计费标记；部分手机热点可能无法识别，可手动选择节省流量。"
	if metered {
		v.NetworkLabel = "计费网络"
		v.NetworkDetail = "检测到计费、低数据模式或 OpenHarmony 设备标记；自动模式按计费网络处理。"
	}
	if metered {
		v.Titles[0] = "自动（计费网络）"
	}
	smart := "smart"
	if cfg != nil {
		v.FNID = cfg.FNID
		v.ManualAvailable = true
		smart, err = m.smartMode(cfg.FNID)
		if err != nil {
			return v, err
		}
	}
	policy, err := readCellularPreference(m.cellularPath())
	if err != nil {
		return v, err
	}
	v.Mode = "auto"
	if smart == "dns" {
		v.Mode = "dns"
	} else if smart == "manual" {
		v.Mode = "manual"
	} else if policy.Mode == "off" {
		v.Mode = "performance"
	} else if policy.Mode == "on" {
		v.Mode = "saving"
	}
	switch v.Mode {
	case "auto":
		v.Description = "普通网络优先性能，计费网络节省流量。"
	case "performance":
		v.Index = 1
		v.Description = "自动优选入口，可能产生额外流量消耗。"
	case "saving":
		v.Index = 2
		v.Description = "仅做必要的入口选择，减少额外流量消耗。"
	case "dns":
		v.Index = 4
		v.Smart = false
		v.Action = "触发选择"
		v.Description = "使用隧道域名的 DNS 解析结果，不进行入口优选。"
	case "manual":
		v.Index = 3
		v.Smart = false
		v.Editable = true
		v.Action = "一键配置"
		v.Description = "自行填写入口 IP，也可使用一键配置。"
	}
	v.Available = true
	return v, nil
}

func (m *Manager) SetEntrySelection(ctx context.Context, fn, mode string) (EntrySelectionView, error) {
	policy, target := "auto", "smart"
	switch mode {
	case "auto":
	case "performance":
		policy = "off"
	case "saving":
		policy = "on"
	case "dns":
		target = "dns"
	case "manual":
		target = "manual"
	default:
		return EntrySelectionView{}, errors.New("无效的入口选择模式")
	}
	m.cfEntryEdit.Lock()
	defer m.cfEntryEdit.Unlock()
	before, err := m.EntrySelection(ctx)
	if err != nil {
		return before, err
	}
	if before.FNID != fn {
		return before, errors.New("NAS changed")
	}
	if (mode == "manual" || mode == "dns") && !before.ManualAvailable {
		return before, errors.New("请先选择 NAS")
	}
	if before.Mode == mode {
		return before, nil
	}
	old, readErr := os.ReadFile(m.cellularPath())
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return before, readErr
	}
	if _, err = m.setCellularModeLocked(ctx, fn, policy); err != nil {
		return before, err
	}
	if fn != "" && smartModeChanged(before.Mode, mode) {
		if _, err = m.setSmartModeLocked(ctx, fn, target, true); err != nil {
			unlock, restoreErr := m.store.lockSharedLinks()
			if restoreErr == nil {
				if errors.Is(readErr, os.ErrNotExist) {
					restoreErr = os.Remove(m.cellularPath())
					if errors.Is(restoreErr, os.ErrNotExist) {
						restoreErr = nil
					}
				} else {
					restoreErr = writeClientFileAtomic(m.cellularPath(), old)
				}
				unlock()
			}
			return before, errors.Join(err, restoreErr)
		}
	}
	view, err := m.EntrySelection(ctx)
	view.Changed = true
	if err == nil {
		m.logger.Info("entry selection preference updated", "fn_id", fn, "mode", mode)
	}
	return view, err
}

func smartModeChanged(before, after string) bool {
	project := func(mode string) string {
		if mode == "dns" || mode == "manual" {
			return mode
		}
		return "smart"
	}
	return project(before) != project(after)
}
