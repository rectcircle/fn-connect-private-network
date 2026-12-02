package server

import (
	"fmt"
	"net/http"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

func (s *HTTPServer) cloudflareTestPreview(w http.ResponseWriter, r *http.Request) {
	var in cfTestRequest
	if err := decodeBody(r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	names := map[string]string{"all": "一键自动配置", "tcp": "自动配置 TCP 加速", "protocol": "自动选择隧道协议", "family": "自动选择 IP 版本", "ip": "自动选择 NAS 入口 IP"}
	title, ok := names[in.Mode]
	if !ok {
		s.writeError(w, r, model.NewError(model.ErrorInvalidArgument, "未知的测试项目", false))
		return
	}
	settings := s.Snapshot().Settings.Cloudflare.WithDefaults()
	if in.Settings != nil {
		settings = in.Settings.WithDefaults()
	}
	custom := (in.Mode == "tcp" || in.Mode == "all") && (settings.TCP.Customized || settings.TCP.Source == "manual")
	message := "比较当前项目的连接表现。"
	if in.Mode == "all" {
		message = "依次优化协议、IP 版本、NAS 入口和 TCP 基线，IPv6 不可用时跳过版本对比。"
	}
	if in.Mode == "tcp" {
		message = "依据当前 HTTP 路径的下载速度与延迟估算两个基线，不代表专用算法的实测加速效果。"
	}
	if custom {
		message = "本次将重新计算你设置的两个加速基线。" + message
	}
	message += "每个候选进行一轮下载和上传，下载窗口 10 秒，上传预热后采样 10 秒并等待最后请求完成。网速越快，消耗流量越多。完成后可将推荐填入表单，点击保存后才生效。"
	warning := ""
	if len(in.IPs) > 4 {
		warning = "可能触发创建频控"
	}
	selection := fmt.Sprintf("已选择 %d 个", len(in.IPs))
	if warning != "" {
		selection += " · " + warning
	}
	s.writeJSON(w, 200, map[string]any{"title": title, "message": message, "confirmOverride": custom, "confirmMany": len(in.IPs) > 4, "selectionSummary": selection, "canChoose": len(in.IPs) >= 1 && len(in.IPs) <= 16})
}
