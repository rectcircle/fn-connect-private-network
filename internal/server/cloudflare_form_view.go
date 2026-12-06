package server

import (
	"net/http"
	"net/netip"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type cfFormRequest struct {
	Settings       model.CloudflareSettings  `json:"settings"`
	Reset          bool                      `json:"reset"`
	Recommendation *model.CloudflareSettings `json:"recommendation"`
}

func (s *HTTPServer) cloudflareFormPreview(w http.ResponseWriter, r *http.Request) {
	var in cfFormRequest
	if err := decodeBody(r, &in); err != nil {
		s.writeError(w, r, err)
		return
	}
	saved := s.Snapshot().Settings.Cloudflare.WithDefaults()
	draft := in.Settings
	if draft.EdgeIP != "" {
		draft.EdgeMode = "manual"
	} else {
		draft.EdgeMode = "auto"
		if !in.Reset && saved.EdgeMode == "auto" {
			draft.EdgeIP = saved.EdgeIP
		}
	}
	draft.TCP.Source = saved.TCP.Source
	draft.TCP.CalibratedAt = saved.TCP.CalibratedAt
	draft.TCP.Customized = saved.TCP.Customized
	defaults := model.CloudflareSettings{Enabled: saved.Enabled}.WithDefaults()
	if in.Reset {
		draft.TCP.Source = "default"
		draft.TCP.CalibratedAt = ""
		draft.TCP.Customized = false
	}
	if draft.TCP.WindowBytes != saved.TCP.WindowBytes || draft.TCP.PacingBPS != saved.TCP.PacingBPS {
		draft.TCP.Source = "manual"
	}
	if in.Reset && draft.TCP.WindowBytes == defaults.TCP.WindowBytes && draft.TCP.PacingBPS == defaults.TCP.PacingBPS {
		draft.TCP.Source = "default"
	}
	if in.Recommendation != nil {
		if report := s.cfLastTest.Load(); report != nil && report.Stage == "recommended" && report.Settings == *in.Recommendation && draft.TCP.WindowBytes == report.Settings.TCP.WindowBytes && draft.TCP.PacingBPS == report.Settings.TCP.PacingBPS {
			algorithm := draft.TCP.Algorithm
			draft.TCP = report.Settings.TCP
			draft.TCP.Algorithm = algorithm
		}
	}
	incompatible := false
	if draft.EdgeIP != "" && draft.IPVersion != "auto" {
		a, e := netip.ParseAddr(draft.EdgeIP)
		incompatible = e != nil || (draft.IPVersion == "6") != a.Is6()
	}
	dirty := draft != saved
	message := ""
	if incompatible {
		message = "当前入口 IP 与 IP 版本不一致，请选择对应版本的 IP 或自动。"
	}
	valid := draft.Validate() == nil
	s.writeJSON(w, 200, map[string]any{"settings": draft, "defaults": defaults, "dirty": dirty, "canSave": dirty && valid && !incompatible, "mismatch": message, "connectionEditable": draft.Enabled, "baselineEditable": draft.TCP.Algorithm == "fncpn"})
}
