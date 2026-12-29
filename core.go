package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

var ErrEvidenceMissing = errors.New("DSS_API_EVIDENCE_REQUIRED: exact DSS build, authorized official API guide, API license and upstream acceptance are missing")
var ErrUnbound = errors.New("channel is not bound")

// All types below are OUR normalized internal model, not Dahua wire fields.
type Config struct {
	BaseURL, Product, Version, AccessID                 string
	Profile, Username, Password, PreviewMode, EventMode string
}

func configFrom(m map[string]any) (Config, error) {
	c := Config{BaseURL: value(m, "base_url"), Product: value(m, "dss_product"), Version: value(m, "dss_version"), AccessID: value(m, "access_point_id"), Profile: value(m, "api_profile"), Username: value(m, "username"), Password: passwordValue(m), PreviewMode: value(m, "preview_mode"), EventMode: value(m, "event_mode")}
	u, e := url.Parse(c.BaseURL)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return c, errors.New("base_url must be an HTTPS origin without credentials, path, query or fragment")
	}
	c.BaseURL = strings.TrimRight(c.BaseURL, "/")
	if c.Product == "" || c.Version == "" {
		return c, errors.New("exact dss_product and dss_version are required; no supported version is certified yet")
	}
	if c.Profile != "" && c.Profile != ossProfile {
		return c, errors.New("unsupported DSS experimental profile")
	}
	if c.PreviewMode == "" {
		c.PreviewMode = "rtsp"
	}
	if c.PreviewMode != "hls" && c.PreviewMode != "rtsp" {
		return c, errors.New("invalid preview mode")
	}
	if c.EventMode == "" {
		c.EventMode = "disabled"
	}
	if c.EventMode != "disabled" && c.EventMode != "lab-poll" {
		return c, errors.New("invalid event mode")
	}
	return c, nil
}
func value(m map[string]any, k string) string { s, _ := m[k].(string); return strings.TrimSpace(s) }
func marshal(v any) string                    { b, _ := json.Marshal(v); return string(b) }
func clone(m map[string]any) map[string]any {
	n := map[string]any{}
	for k, v := range m {
		n[k] = v
	}
	return n
}
func deviceNumber(accessID, origin, id string) string {
	h := sha256.Sum256([]byte(marshal([]string{accessID, origin, id})))
	return "dss-" + hex.EncodeToString(h[:16])
}

type Organization struct{ ID, ParentID, Name string }
type Channel struct {
	ID, OrganizationID, Name string
	Online                   *bool
	ObservedAt               time.Time
}
type Inventory struct {
	Organizations []Organization
	Channels      []Channel
}
type Preview struct {
	URL       string
	ExpiresAt time.Time
}
type Alarm struct {
	ID, ChannelID, Kind, Phase string
	OccurredAt                 time.Time
}

// Subscribe must block, honor ctx, and return ONLY after all its callbacks finish.
// A wire adapter must prove auth, pagination, token refresh and resubscribe semantics.
type Provider interface {
	Inventory(context.Context) (Inventory, error)
	Preview(context.Context, string) (Preview, error)
	Subscribe(context.Context, []string, func(Alarm) error) error
}
type Factory func(Config) (Provider, error)

func blockedProvider(Config) (Provider, error) { return nil, ErrEvidenceMissing }

func normalize(in Inventory) (Inventory, error) {
	if len(in.Organizations) > 100000 || len(in.Channels) > 100000 {
		return Inventory{}, errors.New("inventory too large")
	}
	orgs := map[string]Organization{}
	for _, o := range in.Organizations {
		if o.ID == "" {
			return Inventory{}, errors.New("empty organization ID")
		}
		if _, ok := orgs[o.ID]; ok {
			return Inventory{}, errors.New("duplicate organization ID")
		}
		orgs[o.ID] = o
	}
	// Three color walk is linear, including deep hierarchies.
	colors := map[string]int{}
	for id := range orgs {
		var path []string
		next := id
		for next != "" && colors[next] != 2 {
			if colors[next] == 1 {
				return Inventory{}, errors.New("organization cycle")
			}
			o, ok := orgs[next]
			if !ok {
				return Inventory{}, errors.New("missing parent organization")
			}
			colors[next] = 1
			path = append(path, next)
			next = o.ParentID
		}
		for _, p := range path {
			colors[p] = 2
		}
	}
	seen := map[string]bool{}
	for _, c := range in.Channels {
		if c.ID == "" || seen[c.ID] {
			return Inventory{}, errors.New("empty or duplicate channel ID")
		}
		seen[c.ID] = true
		if c.OrganizationID != "" {
			if _, ok := orgs[c.OrganizationID]; !ok {
				return Inventory{}, errors.New("missing channel organization")
			}
		}
		if c.Online != nil && c.ObservedAt.IsZero() {
			return Inventory{}, errors.New("online status requires observed time")
		}
	}
	out := Inventory{append([]Organization(nil), in.Organizations...), append([]Channel(nil), in.Channels...)}
	sort.Slice(out.Organizations, func(i, j int) bool { return out.Organizations[i].ID < out.Organizations[j].ID })
	sort.Slice(out.Channels, func(i, j int) bool { return out.Channels[i].ID < out.Channels[j].ID })
	return out, nil
}

type Binding struct {
	DeviceID, ChannelID, Token string
	Config                     Config
}
type Core struct {
	mu       sync.RWMutex
	bindings map[string]Binding
	factory  Factory
	changed  chan struct{}
}

func newCore(f Factory) *Core {
	return &Core{bindings: map[string]Binding{}, factory: f, changed: make(chan struct{})}
}
func validateBindings(all []Binding) (map[string]Binding, error) {
	next := map[string]Binding{}
	seen := map[string]bool{}
	for _, b := range all {
		if b.DeviceID == "" || b.ChannelID == "" || b.Config.AccessID == "" {
			return nil, errors.New("binding requires platform device, access point and exact channel IDs")
		}
		if _, ok := next[b.DeviceID]; ok {
			return nil, errors.New("duplicate platform device")
		}
		k := marshal([]string{b.Config.AccessID, b.ChannelID})
		if seen[k] {
			return nil, errors.New("channel bound twice in same access point")
		}
		seen[k] = true
		next[b.DeviceID] = b
	}
	return next, nil
}
func (c *Core) Replace(all []Binding) error {
	next, e := validateBindings(all)
	if e != nil {
		return e
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	same := len(c.bindings) == len(next)
	if same {
		for id, b := range next {
			if c.bindings[id] != b {
				same = false
				break
			}
		}
	}
	if !same {
		c.bindings = next
		close(c.changed)
		c.changed = make(chan struct{})
	}
	return nil
}
func (c *Core) Snapshot() []Binding {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Binding, 0, len(c.bindings))
	for _, b := range c.bindings {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}
func (c *Core) Discover(ctx context.Context, cfg Config) (Inventory, error) {
	p, e := c.factory(cfg)
	if e != nil {
		return Inventory{}, e
	}
	in, e := p.Inventory(ctx)
	if e != nil {
		return Inventory{}, errors.New("DSS inventory unavailable")
	}
	return normalize(in)
}
func (c *Core) Preview(ctx context.Context, deviceID string, now time.Time) (Preview, error) {
	c.mu.RLock()
	defer c.mu.RUnlock() // unbind waits for the in-flight request to finish
	b, ok := c.bindings[deviceID]
	if !ok {
		return Preview{}, ErrUnbound
	}
	p, e := c.factory(b.Config)
	if e != nil {
		return Preview{}, e
	}
	v, e := p.Preview(ctx, b.ChannelID)
	if e != nil {
		return Preview{}, errors.New("DSS preview unavailable")
	}
	u, e := url.Parse(v.URL)
	if e != nil || u.Host == "" || (!v.ExpiresAt.IsZero() && !v.ExpiresAt.After(now)) {
		return Preview{}, errors.New("invalid or expired DSS preview")
	}
	switch u.Scheme {
	case "https", "http", "rtsp", "rtsps":
	default:
		return Preview{}, errors.New("unsupported DSS preview scheme")
	}
	return v, nil // no caching, telemetry, logging, media fetch or persistence
}
func statusTelemetry(c Channel) (map[string]any, bool) {
	if c.Online == nil || c.ObservedAt.IsZero() {
		return nil, false
	}
	return map[string]any{"online": *c.Online, "observed_at": c.ObservedAt.UTC().Format(time.RFC3339Nano)}, true
}
func bindingFor(device map[string]any, cfg map[string]any) (Binding, error) {
	c, e := configFrom(cfg)
	if e != nil {
		return Binding{}, e
	}
	b := Binding{DeviceID: value(device, "id"), ChannelID: value(cfg, "channel_id"), Config: c}
	v := parseMap(device["voucher"])
	b.Token = value(v, "username")
	if _, e = validateBindings([]Binding{b}); e != nil {
		return Binding{}, e
	}
	return b, nil
}
func parseMap(v any) map[string]any {
	var m map[string]any
	switch x := v.(type) {
	case string:
		_ = json.Unmarshal([]byte(x), &m)
	case map[string]any:
		m = clone(x)
	}
	return m
}

// Snapshot and its notification epoch are read under one lock to prevent a
// missed binding update between snapshot read and the supervisor wait.
func (c *Core) subscriptionSnapshot() ([]Binding, <-chan struct{}) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Binding, 0, len(c.bindings))
	for _, b := range c.bindings {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out, c.changed
}

func passwordValue(m map[string]any) string { s, _ := m["password"].(string); return s }
