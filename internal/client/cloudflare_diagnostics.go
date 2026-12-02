package client

import (
	"fmt"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"strings"
)

// Reading diagnostics never triggers probes or optimization.
func (m *Manager) cloudflareDiagnosticLines(fn string, status model.ClientStatus) []string {
	if status.Path != "cloudflare" {
		return nil
	}
	mode, err := m.smartMode(fn)
	if err != nil {
		return []string{"Cloudflare：入口设置读取失败"}
	}
	label := map[string]string{"dns": "DNS 解析", "manual": "手动指定", "smart": "智能选择"}[mode]
	out := []string{"Cloudflare 入口选择：" + label}
	if b, ok := m.bridge.(interface{ CloudflareDestination() string }); ok {
		if ip := b.CloudflareDestination(); ip != "" {
			out = append(out, "当前入口："+ip)
		}
	}
	connected := "尚未建立"
	if m.bridge.Connected() {
		connected = "已建立"
	}
	out = append(out, "WSS 通道："+connected)
	if b, ok := m.bridge.(interface{ SharedTraffic() (uint64, uint64, bool) }); ok {
		tx, rx, alive := b.SharedTraffic()
		if alive {
			out = append(out, fmt.Sprintf("WSS 累计传输：发送 %.2f MiB · 接收 %.2f MiB", float64(tx)/(1024*1024), float64(rx)/(1024*1024)))
		}
	}
	if mode == "smart" {
		m.smartMu.Lock()
		state := m.smartState
		m.smartMu.Unlock()
		if strings.TrimSpace(state) != "" {
			out = append(out, state)
		}
	}
	out = append(out, "通道已连接不代表传输质量正常；入口指标仅反映设备到 Cloudflare。")
	return out
}
