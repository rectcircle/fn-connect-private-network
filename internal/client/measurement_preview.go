package client

import (
	"context"
	"errors"
	"strings"
)

type MeasurementPreviewRequest struct {
	Kind string `json:"kind"`
	Link string `json:"link"`
}
type MeasurementPreview struct {
	Title    string   `json:"title"`
	Messages []string `json:"messages"`
	Action   string   `json:"action"`
	Link     string   `json:"link,omitempty"`
	Review   bool     `json:"review"`
}

func (m *Manager) MeasurementPreview(ctx context.Context, in MeasurementPreviewRequest) (MeasurementPreview, error) {
	cfg, err := m.store.Load()
	if err != nil {
		return MeasurementPreview{}, err
	}
	if cfg == nil || cfg.FNID == "" {
		return MeasurementPreview{}, errors.New("请先登录 NAS")
	}
	if in.Kind == "entry" {
		mode, err := m.smartMode(cfg.FNID)
		if err != nil {
			return MeasurementPreview{}, err
		}
		if mode == "dns" {
			return MeasurementPreview{}, errors.New("DNS 模式不进行入口优选，请切换入口选择方式后重试")
		}
		out := MeasurementPreview{Title: "一键自动配置 Cloudflare 入口？", Action: "optimize-cloudflare-entry", Review: true, Messages: []string{"先筛选最多 200 个候选，再测试最多 6 个新入口和当前入口。下载窗口 10 秒，上传采样 10 秒并等待最后请求确认；测试仅反映设备到 Cloudflare 入口的速度。"}}
		if mode == "smart" {
			out.Action = "optimize-smart-cloudflare"
			out.Review = false
		}
		if m.cellularEnabled() {
			out.Messages = append([]string{"当前已按节省流量处理。本次手动选择会产生额外流量消耗，是否继续？"}, out.Messages...)
		} else {
			out.Messages = append([]string{"本次选择会产生额外流量消耗，是否继续？"}, out.Messages...)
		}
		return out, nil
	}
	if in.Kind != "link" {
		return MeasurementPreview{}, errors.New("未知的测速项目")
	}
	links, err := speedTestLinks(in.Link)
	if err != nil {
		return MeasurementPreview{}, err
	}
	impact := "测试期间会重新建立连接，现有连接可能短暂中断。"
	if len(links) == 1 && links[0] == "cloudflare-http" {
		impact = "通过 Cloudflare HTTP 测试，不切换当前连接；可能启动 NAS 隧道并占用带宽。"
	}
	return MeasurementPreview{Title: "开始网络链路测试？", Action: "speedtest", Link: strings.Join(links, ","), Messages: []string{impact, "测试结果仅供参考，会受到当前设备与 NAS 当时的网络状况及可用带宽影响；使用 FN Connect 时，还受中转服务器带宽限制。"}}, nil
}
