package cloudflare

import (
	"math"
	"regexp"
	"strings"
)

// MeasurementView is a presentation-independent snapshot. UIs format values but
// never infer completion, eligibility or recommendation from sample counts.
type MeasurementView struct {
	Groups  []MeasurementGroup `json:"groups,omitempty"`
	Steps   []MeasurementStep  `json:"steps"`
	Rows    []MeasurementRow   `json:"rows"`
	Status  string             `json:"status"`
	Summary string             `json:"summary,omitempty"`
	Detail  string             `json:"detail,omitempty"`
	Scope   string             `json:"scope"`
}
type MeasurementGroup struct {
	ID      string           `json:"id"`
	Label   string           `json:"label"`
	State   string           `json:"state"`
	Rows    []MeasurementRow `json:"rows"`
	Summary MeasurementRow   `json:"summary"`
}
type MeasurementStep struct {
	Label string `json:"label"`
	State string `json:"state"`
}
type MeasurementRow struct {
	Group         string   `json:"group,omitempty"`
	ID            string   `json:"id"`
	IP            string   `json:"ip,omitempty"`
	Family        string   `json:"family,omitempty"`
	Protocol      string   `json:"protocol,omitempty"`
	Location      string   `json:"location,omitempty"`
	Label         string   `json:"label,omitempty"`
	Download      *float64 `json:"downloadMbps,omitempty"`
	Upload        *float64 `json:"uploadMbps,omitempty"`
	Latency       *float64 `json:"latencyMs,omitempty"`
	Score         *float64 `json:"score,omitempty"`
	DownloadBytes int64    `json:"downloadBytes,omitempty"`
	UploadBytes   int64    `json:"uploadBytes,omitempty"`
	DownloadMS    int64    `json:"downloadMs,omitempty"`
	UploadMS      int64    `json:"uploadMs,omitempty"`
	TestedAt      string   `json:"testedAt,omitempty"`
	State         string   `json:"state"`
	Status        string   `json:"status"`
	Detail        string   `json:"detail,omitempty"`
	Eligible      bool     `json:"eligible"`
	Recommended   bool     `json:"recommended"`
	Current       bool     `json:"current"`
	Applied       bool     `json:"applied"`
	Direction     string   `json:"direction,omitempty"`
	ElapsedMS     int64    `json:"elapsedMs,omitempty"`
	TargetMS      int64    `json:"targetMs,omitempty"`
}

var diagnosticURL = regexp.MustCompile(`https?://[^\s"<>]+`)

func Diagnostic(text string) string {
	text = diagnosticURL.ReplaceAllString(text, "[地址]")
	if len(text) > 2048 {
		text = text[:2048]
	}
	return text
}
func FailureSummary(detail string) string {
	lower := strings.ToLower(detail)
	switch {
	case strings.Contains(lower, "deadline") || strings.Contains(lower, "timeout"):
		return "请求超时"
	case strings.Contains(lower, "cancel"):
		return "已取消"
	case strings.Contains(lower, "auth") || strings.Contains(lower, "token"):
		return "需要重新登录"
	case strings.Contains(lower, "429") || strings.Contains(lower, "频控"):
		return "请求受限"
	default:
		return "测试失败"
	}
}
func Steps(labels []string, index int, terminal bool, failed bool) []MeasurementStep {
	out := make([]MeasurementStep, len(labels))
	for i, label := range labels {
		state := "pending"
		if i < index || terminal && !failed {
			state = "complete"
		} else if i == index {
			state = "running"
			if terminal && failed {
				state = "failed"
			}
		}
		out[i] = MeasurementStep{label, state}
	}
	return out
}
func MeanSamples(samples []Sample, rounds int) (*float64, string, int64, int64) {
	var sum float64
	var count int
	var bytes, ms int64
	var detail string
	for _, s := range samples {
		bytes += s.Bytes
		ms += s.ElapsedMS
		if !s.Complete || s.Mbps <= 0 || math.IsNaN(s.Mbps) || math.IsInf(s.Mbps, 0) {
			if detail == "" {
				detail = s.Error
				if detail == "" {
					detail = "本次没有完整有效结果"
				}
			}
			continue
		}
		sum += s.Mbps
		count++
	}
	if count < max(1, rounds) || detail != "" {
		return nil, Diagnostic(detail), bytes, ms
	}
	value := sum / float64(count)
	return &value, "", bytes, ms
}
func TargetRow(row MeasurementRow, down, up []Sample, rounds int, active, terminal bool, direction string, mbps float64, elapsed, target int64) MeasurementRow {
	var d, u string
	row.Download, d, row.DownloadBytes, row.DownloadMS = MeanSamples(down, rounds)
	row.Upload, u, row.UploadBytes, row.UploadMS = MeanSamples(up, rounds)
	row.State = "pending"
	row.Status = "等待测试"
	row.Eligible = row.Download != nil && row.Upload != nil
	if row.Eligible {
		row.State = "complete"
		row.Status = "已完成"
		score := DuplexScore(*row.Download, *row.Upload)
		row.Score = &score
	}
	if d != "" || u != "" {
		row.State = "failed"
		row.Detail = strings.TrimSpace(d + "\n" + u)
		row.Status = "下载失败"
		if d == "" {
			row.Status = "上传失败"
		}
	}
	if active && !row.Eligible {
		row.State = "running"
		row.Direction = direction
		row.ElapsedMS = elapsed
		row.TargetMS = target
		row.Status = "正在下载"
		if direction == "upload" {
			row.Status = "正在上传"
			if elapsed == 0 {
				row.Status = "等待上传确认"
			} else if elapsed >= target {
				row.Status = "正在完成最后一块上传"
			}
		}
		if mbps > 0 {
			value := mbps
			if direction == "upload" {
				row.Upload = &value
			} else {
				row.Download = &value
			}
		}
	}
	if terminal && !row.Eligible && row.State != "failed" {
		row.State = "failed"
		row.Status = "未完成"
	}
	return row
}
