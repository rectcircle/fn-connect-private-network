package client

import (
	"context"
	"errors"

	cf "github.com/rectcircle/fn-connect-private-network/internal/cloudflare"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type EntryEditRequest struct {
	FNID    string          `json:"fnId"`
	Address cf.AddressDraft `json:"address"`
}
type EntryEditPreview struct {
	Editor   cf.AddressEditor      `json:"editor"`
	Settings model.CloudflareEntry `json:"settings"`
	Changed  bool                  `json:"changed"`
	Confirm  bool                  `json:"confirm"`
	Previous model.CloudflareEntry `json:"previous"`
}

func (m *Manager) PrepareCloudflareEntry(ctx context.Context, in EntryEditRequest) (EntryEditPreview, error) {
	editor := cf.EditAddress(in.Address)
	out := EntryEditPreview{Editor: editor}
	if editor.Error != "" || editor.IP == "" {
		return out, nil
	}
	cfg, e := m.store.Load()
	if e != nil {
		return out, e
	}
	if cfg == nil || cfg.FNID != in.FNID {
		return out, errors.New("NAS 已变化")
	}
	previous, e := m.store.loadEntry(cfg.FNID)
	if e != nil {
		return out, e
	}
	out.Previous = previous
	out.Settings = model.CloudflareEntry{IP: editor.IP, IPVersion: editor.Family, Source: "manual"}.WithDefaults()
	if e := out.Settings.Validate(); e != nil {
		return out, e
	}
	out.Changed = previous.WithDefaults().IP != out.Settings.IP || previous.WithDefaults().IPVersion != out.Settings.IPVersion
	out.Confirm = out.Changed && m.Status().Path == "cloudflare"
	return out, nil
}
