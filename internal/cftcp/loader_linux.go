//go:build linux

package cftcp

import (
	"bytes"
	"fmt"
	"github.com/cilium/ebpf"
	"github.com/cilium/ebpf/link"
	"github.com/cilium/ebpf/rlimit"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
)

type Controller struct {
	collection *ebpf.Collection
	link       link.Link
	settings   model.CloudflareTCPSettings
}

func (c *Controller) Configure(settings model.CloudflareTCPSettings) error {
	if err := VerifyObject(); err != nil {
		return err
	}
	settings = settings.WithDefaults()
	if err := settings.Validate(); err != nil {
		return err
	}
	if c.collection != nil {
		if settings == c.settings {
			return nil
		}
		return fmt.Errorf("TCP policy is still attached to live routes")
	}
	if settings.Algorithm == "system" {
		c.settings = settings
		return nil
	}
	if err := rlimit.RemoveMemlock(); err != nil {
		return fmt.Errorf("prepare BPF memory: %w", err)
	}
	spec, err := ebpf.LoadCollectionSpecFromReader(bytes.NewReader(object))
	if err != nil {
		return err
	}
	collection, err := ebpf.NewCollection(spec)
	if err != nil {
		return fmt.Errorf("load FnCPN TCP algorithm (requires supported kernel BTF/struct_ops): %w", err)
	}
	cfg := struct{ Window, Rate, Pressure uint32 }{uint32(settings.WindowBytes), uint32(settings.PacingBPS), 0}
	if err = collection.Maps["policy"].Update(uint32(0), cfg, ebpf.UpdateAny); err != nil {
		collection.Close()
		return err
	}
	attached, err := link.AttachStructOps(link.StructOpsOptions{Map: collection.Maps["fncpn_cf"]})
	if err != nil {
		collection.Close()
		return err
	}
	c.collection = collection
	c.link = attached
	c.settings = settings
	return nil
}
func (c *Controller) Close() error {
	var err error
	if c.link != nil {
		err = c.link.Close()
		c.link = nil
	}
	if c.collection != nil {
		c.collection.Close()
		c.collection = nil
	}
	return err
}

type Target struct{ Window, Rate, Flags, Rounds uint32 }

func (c *Controller) Targets() ([]Target, error) {
	if c.collection == nil {
		return nil, nil
	}
	it := c.collection.Maps["targets"].Iterate()
	var key uint64
	var value Target
	result := []Target{}
	for it.Next(&key, &value) {
		result = append(result, value)
	}
	return result, it.Err()
}

func (c *Controller) SetPressure(high bool) error {
	if c.collection == nil {
		return nil
	}
	v := uint32(0)
	if high {
		v = 1
	}
	return c.collection.Maps["policy"].Update(uint32(0), struct{ Window, Rate, Pressure uint32 }{uint32(c.settings.WindowBytes), uint32(c.settings.PacingBPS), v}, ebpf.UpdateAny)
}
