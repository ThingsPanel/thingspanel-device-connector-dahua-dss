package main

import (
	"context"
	"errors"
	"sort"
	"time"
)

// ConsumeAlarms is internal and not an unauthenticated HTTP callback. A future
// authorized wire adapter supplies Subscribe. Caller cancels on binding changes.
func (c *Core) ConsumeAlarms(ctx context.Context, accessID string, d *Dedup, send func(Binding, Alarm, string) error) error {
	all := c.Snapshot()
	var channels []string
	var cfg Config
	for _, b := range all {
		if b.Config.AccessID == accessID {
			if len(channels) > 0 && cfg != b.Config {
				return errors.New("inconsistent DSS access point configuration")
			}
			cfg = b.Config
			channels = append(channels, b.ChannelID)
		}
	}
	if len(channels) == 0 {
		return ErrUnbound
	}
	sort.Strings(channels)
	p, e := c.factory(cfg)
	if e != nil {
		return e
	}
	return p.Subscribe(ctx, channels, func(a Alarm) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c.mu.RLock()
		for _, b := range c.bindings {
			if b.Config == cfg && b.ChannelID == a.ChannelID {
				c.mu.RUnlock()
				scope := marshal([]string{cfg.AccessID, cfg.BaseURL})
				_, e := d.Deliver(scope, a, time.Now(), func(k string) error { return send(b, a, k) })
				return e
			}
		}
		c.mu.RUnlock()
		return ErrUnbound // never acknowledge an event for another tenant or an unbound channel
	})
}
