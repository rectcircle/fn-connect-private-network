package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

// All stages run against temporary settings. Only the final report may be
// applied, through the existing snapshot/expiry-checked application boundary.
func (s *HTTPServer) runCFAll(parent context.Context, in cfTestRequest, original model.CloudflareSettings, emit func(CloudflareOptimization) error) (result CloudflareOptimization) {
	ctx, cancel := context.WithTimeout(parent, 32*time.Minute)
	defer cancel()
	ctx = context.WithValue(ctx, cfAccessRunKey{}, &cfAccessRun{})
	id, _ := newID()
	result = CloudflareOptimization{ID: id, Mode: "all", Previous: valueCursor(s.Snapshot().Settings), TestedAt: time.Now().UTC().Format(time.RFC3339), Settings: original, Stage: "testing"}
	defer func() { _ = emit(result) }()
	fail := func(err error) {
		result.Stage = "failed"
		result.Error = model.ErrorDetail(err)
		result.Settings = original
	}
	base := original
	current := s.snapshot().cloudflare
	base.Protocol = actualCFProtocol(base, current)
	if base.IPVersion == "auto" {
		base.IPVersion = current.IPVersion
		if base.IPVersion == "" {
			base.IPVersion = "4"
		}
	}
	reachable6 := func() bool {
		check, stop := context.WithTimeout(ctx, 12*time.Second)
		defer stop()
		ips, _ := cf.ConnectorCandidates(check, s.cfResolver, "6")
		for _, ip := range shuffled(ips) {
			if s.probeCF(check, ip, base.Protocol) == nil {
				return true
			}
			if check.Err() != nil {
				break
			}
		}
		return false
	}
	if base.IPVersion == "6" && !reachable6() {
		base.IPVersion = "4"
		base.EdgeIP = ""
		base.EdgeMode = "auto"
	}
	for index, mode := range []string{"protocol", "family", "ip", "tcp"} {
		if err := ctx.Err(); err != nil {
			fail(err)
			return
		}
		if valueCursor(s.Snapshot().Settings) != result.Previous {
			fail(errors.New("测试期间配置已变化，请重新测试。"))
			return
		}
		request := cfTestRequest{Mode: mode, ConfirmOverride: in.ConfirmOverride}
		if mode == "family" && !reachable6() {
			row := result
			row.Mode = mode
			row.Step = index + 1
			row.Phase = "skipped"
			row.Reason = "当前网络无法使用 IPv6，跳过 IP 版本对比。"
			if err := emit(row); err != nil {
				fail(err)
				return
			}
			continue
		}
		if mode == "ip" {
			ips, err := cf.ConnectorCandidates(ctx, s.cfResolver, base.IPVersion)
			if err != nil {
				fail(err)
				return
			}
			request.IPs = cf.CandidateSubset(shuffled(ips), base.EdgeIP, 4)
		}
		report := s.runCFExperiment(ctx, request, base, true, func(row CloudflareOptimization) error { row.Step = index + 1; return emit(row) })
		result.Samples = append(result.Samples, report.Samples...)
		result.UploadSamples = append(result.UploadSamples, report.UploadSamples...)
		if report.Stage == "failed" || report.Stage == "canceled" {
			fail(fmt.Errorf("%s: %s", mode, report.Error))
			return
		}
		if report.Stage == "recommended" {
			base = report.Settings
		} else {
			fail(errors.New(report.Reason))
			return
		}
	}
	result.Settings = base
	result.Stage = "recommended"
	result.Reason = "推荐已生成，确认填入表单后，点击保存生效。"
	result.TestedAt = time.Now().UTC().Format(time.RFC3339)
	return
}
