package main

import (
	"context"
	"encoding/json"
	"errors"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

type handler struct {
	info      sdk.ConnectorInfo
	core      *Core
	reconcile chan struct{}
	// Must resolve an authenticated platform access-point identity, never a voucher claim.
	resolveScope  func(context.Context, sdk.DeviceListRequest) (string, error)
	afterSnapshot func(context.Context)
}

func newHandler(info sdk.ConnectorInfo) *handler {
	return &handler{info: info, core: newCore(blockedProvider), reconcile: make(chan struct{}, 1), resolveScope: func(context.Context, sdk.DeviceListRequest) (string, error) { return "", ErrEvidenceMissing }}
}
func (h *handler) FormConfig(context.Context) (sdk.FormConfig, error) {
	return sdk.FormConfig{Schema: map[string]any{"type": "object", "title": "大华 DSS 实验接入（开源接口参考，未真机验收）", "properties": map[string]any{
		"base_url": map[string]any{"type": "string", "title": "DSS HTTPS地址"}, "dss_product": map[string]any{"type": "string", "title": "产品名称"}, "dss_version": map[string]any{"type": "string", "title": "完整版本/build"}, "api_profile": map[string]any{"type": "string", "enum": []string{ossProfile}, "default": ossProfile, "title": "实验接口配置"}, "username": map[string]any{"type": "string", "title": "账号"}, "password": map[string]any{"type": "string", "title": "口令", "inputType": "password"}, "preview_mode": map[string]any{"type": "string", "enum": []string{"rtsp", "hls"}, "default": "rtsp"}, "event_mode": map[string]any{"type": "string", "enum": []string{"disabled", "lab-poll"}, "default": "disabled", "description": "lab-poll仅适用于离线模拟，不是DSS事件接口"}}, "required": []string{"base_url", "dss_product", "dss_version", "api_profile", "username", "password"}}}, nil
}
func (h *handler) FormConfigFor(ctx context.Context, r sdk.FormConfigRequest) (sdk.FormConfig, error) {
	if r.FormType == "CFG" {
		return sdk.FormConfig{Schema: map[string]any{"type": "object", "properties": map[string]any{}}}, nil
	}
	return h.FormConfig(ctx)
}
func (h *handler) RawFormDataFor(_ context.Context, r sdk.FormConfigRequest) (any, bool, error) {
	if r.FormType == "VCRT" {
		return map[string]any{}, true, nil
	}
	return nil, false, nil
}
func (h *handler) ListDevices(ctx context.Context, r sdk.DeviceListRequest) (sdk.DeviceListResponse, error) {
	var cfg map[string]any
	if json.Unmarshal([]byte(r.Voucher), &cfg) != nil {
		return sdk.DeviceListResponse{}, errors.New("invalid DSS access-point voucher")
	}
	c, e := configFrom(cfg)
	if e != nil {
		return sdk.DeviceListResponse{}, e
	}
	c.AccessID = "" // untrusted voucher cannot choose a discovery scope
	if h.resolveScope == nil {
		return sdk.DeviceListResponse{}, errors.New("TRUSTED_DISCOVERY_SCOPE_REQUIRED: platform access-point identity is unavailable")
	}
	c.AccessID, e = h.resolveScope(ctx, r)
	if e != nil {
		return sdk.DeviceListResponse{}, e
	}
	if c.AccessID == "" {
		return sdk.DeviceListResponse{}, errors.New("trusted discovery scope unavailable")
	}
	in, e := h.core.Discover(ctx, c)
	if e != nil {
		return sdk.DeviceListResponse{}, e
	}
	if r.Page < 0 || r.PageSize < 0 || r.PageSize > 1000 {
		return sdk.DeviceListResponse{}, errors.New("invalid pagination")
	}
	page, size := r.Page, r.PageSize
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 10
	}
	list := make([]sdk.DiscoveredDevice, 0, len(in.Channels))
	for _, ch := range in.Channels {
		list = append(list, sdk.DiscoveredDevice{DeviceName: ch.Name, DeviceNumber: deviceNumber(c.AccessID, c.BaseURL, ch.ID), Description: "DSS 视频通道", ProtocolConfig: marshal(map[string]string{"channel_id": ch.ID}), AdditionalInfo: marshal(map[string]any{"organization_id": ch.OrganizationID, "online": ch.Online, "observed_at": ch.ObservedAt})})
	}
	start := len(list)
	if page-1 <= len(list)/size {
		start = (page - 1) * size
	}
	if start > len(list) {
		start = len(list)
	}
	end := start + size
	if end > len(list) {
		end = len(list)
	}
	return sdk.DeviceListResponse{Total: len(list), List: list[start:end]}, nil
}

// SDK callbacks only notify; authoritative binding data is reread with managed identity.
func (h *handler) OnEvent(context.Context, sdk.EventNotification) error {
	select {
	case h.reconcile <- struct{}{}:
	default:
	}
	return nil
}
