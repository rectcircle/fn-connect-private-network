//go:build !linux

package linux

import (
	"context"
	"errors"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type cloudflarePolicyState struct{}

func (e *ServerEngine) closeCloudflareLocked() error { return nil }
func (e *ServerEngine) CloudflarePolicy(context.Context, model.CloudflarePolicy) (model.CloudflareTCPStatus, error) {
	return model.CloudflareTCPStatus{}, errors.New("Cloudflare TCP policy requires Linux")
}
