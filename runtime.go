package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	sdk "github.com/thingspanel/device-connector-sdk-go"
)

func managedScope(p *sdk.PlatformClient) func(context.Context, sdk.DeviceListRequest) (string, error) {
	return func(ctx context.Context, r sdk.DeviceListRequest) (string, error) {
		var m map[string]any
		if json.Unmarshal([]byte(r.Voucher), &m) != nil {
			return "", errors.New("invalid voucher")
		}
		wanted, e := configFrom(m)
		if e != nil {
			return "", e
		}
		wanted.AccessID = ""
		raw, e := p.ServiceAccessList(ctx)
		if e != nil {
			return "", errors.New("managed discovery scope lookup failed")
		}
		var all []map[string]any
		if json.Unmarshal(raw, &all) != nil {
			return "", errors.New("managed scope snapshot invalid")
		}
		id := ""
		for _, a := range all {
			c, e := configFrom(parseMap(a["voucher"]))
			if e != nil {
				continue
			}
			c.AccessID = ""
			if c == wanted {
				if id != "" {
					return "", errors.New("ambiguous access points; use distinct DSS accounts or access_name")
				}
				id = value(a, "id")
			}
		}
		if id == "" {
			return "", errors.New("save the DSS access point before discovery")
		}
		return id, nil
	}
}

type mqttConnection struct {
	binding Binding
	client  mqtt.Client
}
type mqttPublisher struct {
	mu      sync.Mutex
	core    *Core
	info    sdk.ConnectorInfo
	clients map[string]mqttConnection
}

func newMQTTPublisher(info sdk.ConnectorInfo, c *Core) *mqttPublisher {
	return &mqttPublisher{info: info, core: c, clients: map[string]mqttConnection{}}
}
func (p *mqttPublisher) publish(ctx context.Context, b Binding, payload map[string]any, status *bool) error {
	p.core.mu.RLock()
	defer p.core.mu.RUnlock()
	if p.core.bindings[b.DeviceID] != b {
		return ErrUnbound
	}
	if b.Token == "" || p.info.MQTTBroker == "" {
		return errors.New("device MQTT identity or broker missing")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	conn, ok := p.clients[b.DeviceID]
	if ok && (conn.binding != b || !conn.client.IsConnected()) {
		conn.client.Disconnect(0)
		delete(p.clients, b.DeviceID)
		ok = false
	}
	wait := func(t mqtt.Token) error {
		timer := time.NewTimer(6 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("MQTT operation deadline exceeded")
		case <-t.Done():
			if t.Error() != nil {
				return errors.New("MQTT operation failed")
			}
			return nil
		}
	}
	if !ok {
		opts := mqtt.NewClientOptions().AddBroker(p.info.MQTTBroker).SetClientID(deviceNumber(p.info.InstanceID, b.Config.AccessID, b.DeviceID)).SetUsername(b.Token).SetConnectTimeout(5 * time.Second).SetWriteTimeout(5 * time.Second).SetAutoReconnect(false)
		client := mqtt.NewClient(opts)
		if e := wait(client.Connect()); e != nil {
			client.Disconnect(0)
			return e
		}
		conn = mqttConnection{b, client}
		p.clients[b.DeviceID] = conn
	}
	bytes, e := json.Marshal(payload)
	if e != nil {
		return e
	}
	if e = wait(conn.client.Publish("devices/telemetry", 1, false, bytes)); e != nil {
		return e
	}
	if status != nil {
		s := []byte("0")
		if *status {
			s = []byte("1")
		}
		return wait(conn.client.Publish("devices/status/"+b.DeviceID, 1, false, s))
	}
	return nil
}
func (p *mqttPublisher) sendAlarm(ctx context.Context, b Binding, a Alarm, key string) error {
	return p.publish(ctx, b, map[string]any{"dss_alarm_key": key, "dss_alarm_kind": a.Kind, "dss_alarm_phase": a.Phase, "dss_alarm_at": a.OccurredAt.UTC().Format(time.RFC3339Nano), "verification_scope": scopeLabel(b.Config)}, nil)
}
func scopeLabel(c Config) string {
	if c.EventMode == "lab-poll" {
		return "lab-simulated"
	}
	return "oss-experimental"
}
func (p *mqttPublisher) prune() {
	all := p.core.Snapshot()
	keep := map[string]Binding{}
	for _, b := range all {
		keep[b.DeviceID] = b
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, v := range p.clients {
		if b, ok := keep[id]; !ok || b != v.binding {
			v.client.Disconnect(0)
			delete(p.clients, id)
		}
	}
}
func (p *mqttPublisher) close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for id, v := range p.clients {
		v.client.Disconnect(100)
		delete(p.clients, id)
	}
}
func (h *handler) pollStatuses(ctx context.Context, p *mqttPublisher) {
	interval := 10 * time.Second
	if v, e := time.ParseDuration(os.Getenv("DSS_POLL_INTERVAL")); e == nil && v >= time.Second {
		interval = v
	}
	timer := time.NewTicker(interval)
	defer timer.Stop()
	for {
		all := h.core.Snapshot()
		group := map[Config]Inventory{}
		for _, b := range all {
			in, ok := group[b.Config]
			if !ok {
				var e error
				in, e = h.core.Discover(ctx, b.Config)
				if e != nil {
					continue
				}
				group[b.Config] = in
			}
			for _, ch := range in.Channels {
				if ch.ID == b.ChannelID {
					payload, ok := statusTelemetry(ch)
					if ok {
						payload["verification_scope"] = scopeLabel(b.Config)
						_ = p.publish(ctx, b, payload, ch.Online)
					}
					break
				}
			}
		}
		p.prune()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
func runtimeHTTP(server http.Handler, h *handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/dss/preview" && r.URL.Path != "/api/v1/dss/state" {
			server.ServeHTTP(w, r)
			return
		}
		token := h.info.RuntimeToken
		if token == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/dss/state" {
			_ = json.NewEncoder(w).Encode(map[string]any{"bindings": len(h.core.Snapshot()), "profile": ossProfile})
			return
		}
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		var body struct {
			DeviceID string `json:"device_id"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(&body) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		v, e := h.core.Preview(ctx, body.DeviceID, time.Now())
		if e != nil {
			http.Error(w, "preview unavailable", 409)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"url": v.URL, "expiry_known": !v.ExpiresAt.IsZero(), "expires_at": v.ExpiresAt, "profile": ossProfile})
	})
}
