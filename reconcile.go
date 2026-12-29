package main

import (
	"context"
	"encoding/json"
	"errors"
	sdk "github.com/thingspanel/device-connector-sdk-go"
	"log/slog"
	"time"
)

func startReconciliation(ctx context.Context, p *sdk.PlatformClient, h *handler) {
	if h.info.BackendURL == "" {
		return
	}
	timer := time.NewTicker(60 * time.Second)
	defer timer.Stop()
	for {
		if e := reconcileOnce(ctx, p, h); e != nil {
			if sdk.IsAuthFailure(e) {
				_ = h.core.Replace(nil)
				if h.afterSnapshot != nil {
					h.afterSnapshot(ctx)
				}
				slog.Error("managed identity rejected; bindings cleared")
				return
			}
			slog.Warn("binding reconciliation failed; previous complete snapshot retained")
		}
		select {
		case <-ctx.Done():
			return
		case <-h.reconcile:
		case <-timer.C:
		}
	}
}
func reconcileOnce(ctx context.Context, p *sdk.PlatformClient, h *handler) error {
	raw, e := p.ServiceAccessList(ctx)
	if e != nil {
		return e
	}
	if len(raw) == 0 || string(raw) == "null" {
		return errors.New("missing service-access snapshot")
	}
	var accesses []map[string]any
	if e = json.Unmarshal(raw, &accesses); e != nil {
		return errors.New("invalid service-access snapshot")
	}
	var bindings []Binding
	for _, a := range accesses {
		id := value(a, "id")
		voucher := parseMap(a["voucher"])
		if id == "" || voucher == nil {
			return errors.New("invalid access-point identity or voucher")
		}
		devices, ok := a["devices"].([]any)
		if a["devices"] == nil {
			devices = []any{}
			ok = true
		}
		if !ok {
			return errors.New("invalid devices snapshot")
		}
		for _, v := range devices {
			dev, ok := v.(map[string]any)
			if !ok {
				return errors.New("invalid bound device")
			}
			cfg := clone(voucher)
			per := parseMap(dev["protocol_config"])
			cfg["channel_id"] = value(per, "channel_id")
			cfg["access_point_id"] = id // tenant/device config cannot override access origin or managed scope
			b, e := bindingFor(dev, cfg)
			if e != nil {
				return e
			}
			bindings = append(bindings, b)
		}
	}
	if e = h.core.Replace(bindings); e != nil {
		return e
	}
	if h.afterSnapshot != nil {
		h.afterSnapshot(ctx)
	}
	return nil
}
