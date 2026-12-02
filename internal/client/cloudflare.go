package client

import (
	"context"
	"errors"
	"time"

	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type cloudflareActivator interface {
	ActivateCloudflare(context.Context, string) (model.ClientConfiguration, error)
}

// Preparation has its own budget; tunnel startup never consumes WG handshake time.
func prepareCloudflare(ctx context.Context, remote RemoteService, deviceID string) (model.CloudflareStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	activator, ok := remote.(cloudflareActivator)
	if !ok {
		return model.CloudflareStatus{}, model.NewError(model.ErrorUnavailable, "无法准备 Cloudflare 隧道", true)
	}
	configuration, err := activator.ActivateCloudflare(ctx, deviceID)
	if err != nil {
		return model.CloudflareStatus{}, err
	}
	watcher, ok := remote.(ConfigurationWatcher)
	cursor := ""
	for {
		cf := configuration.Cloudflare
		if !cf.Enabled {
			return cf, &unavailableLinkError{reason: "cloudflare_disabled", message: "NAS 未启用 Cloudflare 隧道"}
		}
		if cf.State == "failed" && cf.LastError != nil {
			return cf, model.WrapError(model.ErrorUnavailable, "Cloudflare 隧道启动失败", true, cf.LastError)
		}
		if cf.State == "ready" && cf.InstanceID != "" && cf.RelayURL != "" {
			return cf, nil
		}
		if !ok {
			return cf, model.NewError(model.ErrorUnavailable, "无法等待 Cloudflare 隧道就绪", true)
		}
		result, err := watcher.WatchConfiguration(ctx, deviceID, cursor)
		if err != nil {
			if cf.LastError != nil {
				return cf, model.WrapError(model.ErrorUnavailable, "Cloudflare 隧道连接失败", true, errors.Join(cf.LastError, err))
			}
			if errors.Is(err, context.DeadlineExceeded) {
				return cf, model.WrapError(model.ErrorTimeout, "等待 Cloudflare 隧道就绪超时", true, err)
			}
			return cf, model.WrapError(model.ErrorUnavailable, "准备 Cloudflare 隧道失败", true, err)
		}
		cursor = result.Cursor
		if result.Changed {
			configuration = result.Configuration
		}
	}
}
